package npm

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/lyonbrown4d/regimux/internal/config"
	"github.com/lyonbrown4d/regimux/internal/ecosystem"
	"github.com/lyonbrown4d/regimux/internal/transfer"
	"github.com/lyonbrown4d/regimux/internal/upstreamhttp"
)

func (s *Service) fetch(ctx context.Context, cfg config.UpstreamConfig, upstreamAlias string, requestRoute route, method string) (*upstreamFetch, error) {
	endpoints := ecosystem.UpstreamEndpoints(ctx, s.metadata, ecosystem.NPM, upstreamAlias, cfg)
	var lastErr error
	for index, endpoint := range endpoints {
		requestURL := strings.TrimRight(endpoint, "/") + "/" + strings.TrimLeft(requestRoute.UpstreamTail, "/")
		requestURL = urlWithQuery(requestURL, requestRoute.Query)
		resp, err := s.fetchURL(ctx, cfg, endpoint, requestURL, method, requestRoute.MetadataAccept, index+1 < len(endpoints))
		switch {
		case err != nil:
			lastErr = err
		case index+1 == len(endpoints) || !ecosystem.CanFallbackMirrorStatus(cfg, endpoint, resp.status):
			return resp, nil
		}
		if ctx.Err() != nil {
			return nil, wrapError(ctx.Err(), "fetch npm upstream")
		}
	}
	if lastErr == nil {
		lastErr = errors.New("no npm upstream endpoint is configured")
	}
	return nil, wrapError(lastErr, "fetch npm upstream")
}

func (s *Service) fetchURL(ctx context.Context, cfg config.UpstreamConfig, registryBaseURL, requestURL, method, accept string, hasNext bool) (*upstreamFetch, error) {
	headers := http.Header{}
	headers.Set("User-Agent", "regimux/dev")
	headers.Set("Accept-Encoding", "identity")
	if accept != "" {
		headers.Set("Accept", accept)
	}
	request := upstreamhttp.Request{Method: requestMethod(method), URL: requestURL, Headers: headers, Auth: cfg.Auth}
	resp, err := upstreamhttp.OpenStream(ctx, cfg.HTTP.AttemptTimeout, upstreamhttp.DefaultBodyIdleTimeout,
		func(attemptCtx context.Context) (*upstreamhttp.Response, error) {
			return s.doFetch(attemptCtx, cfg, requestURL, request)
		})
	if err != nil {
		return nil, wrapError(err, "send npm upstream request")
	}
	if hasNext && ecosystem.CanFallbackMirrorStatus(cfg, registryBaseURL, resp.Status) {
		closeReadCloser(resp.Body, s.logger, "close fallback npm upstream body")
		return &upstreamFetch{status: resp.Status}, nil
	}
	upstreamBody := s.recoverNPMUpstreamBody(ctx, cfg, request, resp)
	defer closeReadCloser(upstreamBody, s.logger, "close npm upstream response body")
	if accept != "" && resp.Status == http.StatusOK && request.Method == http.MethodGet {
		upstreamBody = io.NopCloser(io.LimitReader(upstreamBody, npmMetadataMaxBytes+1))
	}
	materialized, err := resp.MaterializeBody(upstreamBody, "regimux-npm-upstream-*")
	if err != nil {
		return nil, wrapError(err, "materialize npm proxy upstream body")
	}
	return &upstreamFetch{
		status:          resp.Status,
		headers:         resp.Headers,
		body:            materialized,
		requestURL:      requestURL,
		registryBaseURL: registryBaseURL,
	}, nil
}

func (s *Service) recoverNPMUpstreamBody(ctx context.Context, cfg config.UpstreamConfig, request upstreamhttp.Request, resp *upstreamhttp.Response) io.ReadCloser {
	if resp.Status != http.StatusOK {
		return resp.Body
	}
	return transfer.HTTPRecovery(ctx, request.Method, resp.Headers, resp.Body, "", func(retryCtx context.Context, retryHeaders http.Header) (*transfer.Response, error) {
		continuedRequest := request
		continuedRequest.Headers = request.Headers.Clone()
		mergeNPMHeaders(continuedRequest.Headers, retryHeaders)
		continued, err := upstreamhttp.OpenStream(retryCtx, cfg.HTTP.AttemptTimeout, upstreamhttp.DefaultBodyIdleTimeout,
			func(attemptCtx context.Context) (*upstreamhttp.Response, error) {
				return s.doFetch(attemptCtx, cfg, request.URL, continuedRequest)
			})
		if err != nil {
			return nil, wrapError(err, "resume npm upstream request")
		}
		return &transfer.Response{Status: continued.Status, Headers: continued.Headers, Body: continued.Body, Size: contentLength(continued.Headers)}, nil
	})
}

func mergeNPMHeaders(target, source http.Header) {
	for key, values := range source {
		target[key] = append([]string(nil), values...)
	}
}

func (s *Service) doFetch(ctx context.Context, cfg config.UpstreamConfig, baseURL string, req upstreamhttp.Request) (*upstreamhttp.Response, error) {
	if s.client != nil {
		resp, err := upstreamhttp.RawDo(ctx, s.client, req)
		if err != nil {
			return nil, wrapError(err, "send npm upstream raw request")
		}
		return resp, nil
	}
	client, err := s.clientFor(cfg, baseURL)
	if err != nil {
		return nil, err
	}
	resp, err := upstreamhttp.Do(ctx, client, req)
	if err != nil {
		return nil, wrapError(err, "send npm upstream clientx request")
	}
	return resp, nil
}
