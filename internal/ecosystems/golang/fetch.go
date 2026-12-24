package golang

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	clienthttp "github.com/arcgolabs/clientx/http"
	"github.com/lyonbrown4d/regimux/internal/config"
	"github.com/lyonbrown4d/regimux/internal/ecosystem"
	"github.com/lyonbrown4d/regimux/internal/spool"
	"github.com/lyonbrown4d/regimux/internal/transfer"
	"github.com/lyonbrown4d/regimux/internal/upstreamhttp"
)

func (s *Service) fetch(ctx context.Context, cfg config.UpstreamConfig, upstreamAlias string, requestRoute route, method string) (*upstreamFetch, error) {
	endpoints := ecosystem.UpstreamEndpoints(ctx, s.metadata, ecosystem.Go, upstreamAlias, cfg)
	var lastErr error
	for index, endpoint := range endpoints {
		resp, err := s.fetchEndpoint(ctx, cfg, endpoint, requestRoute.Tail, method, index+1 < len(endpoints))
		if err == nil {
			if index+1 == len(endpoints) || !ecosystem.CanFallbackMirrorStatus(cfg, endpoint, resp.status) {
				return resp, nil
			}
		} else {
			lastErr = err
		}
		if ctx.Err() != nil {
			return nil, wrapError(ctx.Err(), "fetch golang upstream")
		}
	}
	if lastErr == nil {
		lastErr = errors.New("no go upstream endpoint is configured")
	}
	return nil, wrapError(lastErr, "fetch go proxy upstream")
}

func (s *Service) fetchEndpoint(ctx context.Context, cfg config.UpstreamConfig, endpoint, tail, method string, hasNext bool) (*upstreamFetch, error) {
	requestURL := strings.TrimRight(endpoint, "/") + "/" + tail
	headers := http.Header{}
	headers.Set("User-Agent", "regimux/dev")
	headers.Set("Accept-Encoding", "identity")
	client, err := s.clientFor(cfg, endpoint)
	if err != nil {
		return nil, err
	}
	resp, err := upstreamhttp.OpenStream(ctx, cfg.HTTP.AttemptTimeout, upstreamhttp.DefaultBodyIdleTimeout,
		func(attemptCtx context.Context) (*upstreamhttp.Response, error) {
			return upstreamhttp.Do(attemptCtx, client, upstreamhttp.Request{
				Method: methodOrGet(method), URL: requestURL, Headers: headers, Auth: cfg.Auth,
			})
		})
	if err != nil {
		return nil, wrapError(err, "send golang upstream request")
	}
	if hasNext && ecosystem.CanFallbackMirrorStatus(cfg, endpoint, resp.Status) {
		closeReadCloser(resp.Body, s.logger, "close fallback golang upstream body")
		return &upstreamFetch{status: resp.Status}, nil
	}
	upstreamBody := resp.Body
	if resp.Status == http.StatusOK {
		upstreamBody = transfer.HTTPRecovery(ctx, methodOrGet(method), resp.Headers, upstreamBody, "", func(retryCtx context.Context, retryHeaders http.Header) (*transfer.Response, error) {
			requestHeaders := headers.Clone()
			mergeHeaders(requestHeaders, retryHeaders)
			continued, fetchErr := upstreamhttp.OpenStream(retryCtx, cfg.HTTP.AttemptTimeout, upstreamhttp.DefaultBodyIdleTimeout,
				func(attemptCtx context.Context) (*upstreamhttp.Response, error) {
					return upstreamhttp.Do(attemptCtx, client, upstreamhttp.Request{
						Method: methodOrGet(method), URL: requestURL, Headers: requestHeaders, Auth: cfg.Auth,
					})
				})
			if fetchErr != nil {
				return nil, wrapError(fetchErr, "resume go proxy upstream request")
			}
			return &transfer.Response{Status: continued.Status, Headers: continued.Headers, Body: continued.Body, Size: contentLength(continued.Headers)}, nil
		})
	}
	defer func() {
		if closeErr := upstreamBody.Close(); closeErr != nil {
			s.logger.Warn("close go proxy upstream response body failed", "error", closeErr)
		}
	}()
	materialized, err := materializeHTTPBody(upstreamBody)
	if err != nil {
		return nil, err
	}
	return &upstreamFetch{
		status:  resp.Status,
		headers: resp.Headers,
		body:    materialized,
	}, nil
}

func mergeHeaders(target, source http.Header) {
	for key, values := range source {
		target[key] = append([]string(nil), values...)
	}
}

func (s *Service) clientFor(cfg config.UpstreamConfig, baseURL string) (clienthttp.Client, error) {
	factory := s.factory
	client, err := upstreamhttp.NewClient(factory, cfg, baseURL, "go.clientx")
	if err != nil {
		return nil, wrapError(err, "create go proxy upstream client")
	}
	return client, nil
}

func materializeHTTPBody(body io.ReadCloser) (io.ReadCloser, error) {
	materialized, err := spool.MaterializeReadCloser(body, "regimux-go-upstream-*")
	if err != nil {
		return nil, wrapError(err, "materialize go proxy upstream body")
	}
	return materialized, nil
}
