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
	"github.com/lyonbrown4d/regimux/internal/transfer"
	"github.com/lyonbrown4d/regimux/internal/upstreamhttp"
)

var errNoGoUpstreamEndpoints = errors.New("no go upstream endpoint is configured")

func (s *Service) fetch(ctx context.Context, cfg config.UpstreamConfig, upstreamAlias string, requestRoute route, method string) (*upstreamFetch, error) {
	endpoints := ecosystem.UpstreamEndpoints(ctx, s.metadata, ecosystem.Go, upstreamAlias, cfg)
	lastErr := errNoGoUpstreamEndpoints
	var primaryMiss upstreamFetch
	defer func() {
		closeReadCloser(primaryMiss.body, s.logger, "close unused go proxy primary response body")
	}()
	for index, endpoint := range endpoints {
		canSkipFallbackBody := index+1 < len(endpoints) || primaryMiss.status != 0
		resp, err := s.fetchEndpoint(ctx, cfg, endpoint, requestRoute.Tail, method, canSkipFallbackBody)
		switch {
		case err != nil:
			lastErr = err
		case !ecosystem.CanFallbackMirrorStatus(cfg, endpoint, resp.status):
			return resp, nil
		case isPrimaryMiss(cfg, endpoint, resp.status):
			closeReadCloser(primaryMiss.body, s.logger, "close superseded go proxy primary response body")
			primaryMiss = *resp
		case !canSkipFallbackBody:
			return resp, nil
		default:
			closeReadCloser(resp.body, s.logger, "close unused go proxy mirror response body")
		}
		if ctx.Err() != nil {
			return nil, wrapError(ctx.Err(), "fetch golang upstream")
		}
	}
	if primaryMiss.status != 0 {
		resp := primaryMiss
		primaryMiss.body = nil
		return &resp, nil
	}
	return nil, wrapError(lastErr, "fetch go proxy upstream")
}

func (s *Service) fetchEndpoint(ctx context.Context, cfg config.UpstreamConfig, endpoint, tail, method string, canSkipFallbackBody bool) (*upstreamFetch, error) {
	requestURL := strings.TrimRight(endpoint, "/") + "/" + tail
	headers := http.Header{}
	headers.Set("User-Agent", "regimux/dev")
	headers.Set("Accept-Encoding", "identity")
	client, err := s.clientFor(cfg, endpoint)
	if err != nil {
		return nil, err
	}
	request := upstreamhttp.Request{Method: methodOrGet(method), URL: requestURL, Headers: headers, Auth: cfg.Auth}
	resp, err := upstreamhttp.OpenStream(ctx, cfg.HTTP.AttemptTimeout, upstreamhttp.DefaultBodyIdleTimeout,
		func(attemptCtx context.Context) (*upstreamhttp.Response, error) {
			return upstreamhttp.Do(attemptCtx, client, request)
		})
	if err != nil {
		return nil, wrapError(err, "send golang upstream request")
	}
	if canSkipFallbackBody && ecosystem.CanFallbackMirrorStatus(cfg, endpoint, resp.Status) && !isPrimaryMiss(cfg, endpoint, resp.Status) {
		closeReadCloser(resp.Body, s.logger, "close fallback golang upstream body")
		return &upstreamFetch{status: resp.Status}, nil
	}
	upstreamBody := recoverGoUpstreamBody(ctx, cfg, client, request, resp)
	defer func() {
		if closeErr := upstreamBody.Close(); closeErr != nil {
			s.logger.Warn("close go proxy upstream response body failed", "error", closeErr)
		}
	}()
	materialized, err := resp.MaterializeBody(upstreamBody, "regimux-go-upstream-*")
	if err != nil {
		return nil, wrapError(err, "materialize go proxy upstream body")
	}
	return &upstreamFetch{
		status:  resp.Status,
		headers: resp.Headers,
		body:    materialized,
	}, nil
}

func recoverGoUpstreamBody(ctx context.Context, cfg config.UpstreamConfig, client clienthttp.Client, request upstreamhttp.Request, resp *upstreamhttp.Response) io.ReadCloser {
	if resp.Status != http.StatusOK {
		return resp.Body
	}
	return transfer.HTTPRecovery(ctx, request.Method, resp.Headers, resp.Body, "", func(retryCtx context.Context, retryHeaders http.Header) (*transfer.Response, error) {
		continuedRequest := request
		continuedRequest.Headers = request.Headers.Clone()
		mergeHeaders(continuedRequest.Headers, retryHeaders)
		continued, err := upstreamhttp.OpenStream(retryCtx, cfg.HTTP.AttemptTimeout, upstreamhttp.DefaultBodyIdleTimeout,
			func(attemptCtx context.Context) (*upstreamhttp.Response, error) {
				return upstreamhttp.Do(attemptCtx, client, continuedRequest)
			})
		if err != nil {
			return nil, wrapError(err, "resume go proxy upstream request")
		}
		return &transfer.Response{Status: continued.Status, Headers: continued.Headers, Body: continued.Body, Size: contentLength(continued.Headers)}, nil
	})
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

func isPrimaryMiss(cfg config.UpstreamConfig, endpoint string, status int) bool {
	return (status == http.StatusNotFound || status == http.StatusGone) && endpoint == strings.TrimRight(strings.TrimSpace(cfg.Registry), "/")
}
