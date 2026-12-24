package pypi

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
	"github.com/lyonbrown4d/regimux/internal/upstreamhttp"
)

func (s *Service) fetch(ctx context.Context, cfg config.UpstreamConfig, upstreamAlias string, requestRoute Route, method string) (*upstreamFetch, error) {
	if requestRoute.DirectURL != "" {
		return s.fetchURL(ctx, cfg, urlWithQuery(requestRoute.DirectURL, requestRoute.Query), method)
	}

	endpoints := ecosystem.UpstreamEndpoints(ctx, s.metadata, ecosystem.PyPI, upstreamAlias, cfg)
	var lastErr error
	var lastResponse *upstreamFetch
	for _, endpoint := range endpoints {
		upstreamTail := upstreamTail(endpoint, requestRoute)
		requestURL := strings.TrimRight(endpoint, "/") + "/" + strings.TrimLeft(upstreamTail, "/")
		requestURL = urlWithQuery(requestURL, requestRoute.Query)
		resp, err := s.fetchIndexAttempt(ctx, cfg, requestURL, method)
		if lastResponse != nil {
			closeReadCloser(lastResponse.body, s.logger, "close superseded pypi index response")
		}
		if err == nil && !ecosystem.CanFallbackMirrorStatus(cfg, endpoint, resp.status) {
			return resp, nil
		}
		lastResponse = resp
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	return finishPyPIFetch(lastResponse, lastErr)
}

func finishPyPIFetch(last *upstreamFetch, err error) (*upstreamFetch, error) {
	if last != nil {
		return last, nil
	}
	if err == nil {
		err = errors.New("no pypi upstream endpoint is configured")
	}
	return nil, wrapError(err, "fetch pypi upstream")
}

func (s *Service) fetchIndexAttempt(ctx context.Context, cfg config.UpstreamConfig, requestURL, method string) (*upstreamFetch, error) {
	timeout := cfg.HTTP.AttemptTimeout
	if timeout <= 0 {
		timeout = pypiDefaultAttemptTimeout
	}
	attemptCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return s.fetchURL(attemptCtx, cfg, requestURL, method)
}

func upstreamTail(endpoint string, requestRoute Route) string {
	if requestRoute.Kind == RouteSimple && strings.HasSuffix(strings.TrimRight(endpoint, "/"), "/simple") {
		return strings.TrimPrefix(requestRoute.UpstreamTail, "simple/")
	}
	return requestRoute.UpstreamTail
}

func (s *Service) fetchURL(ctx context.Context, cfg config.UpstreamConfig, requestURL, method string) (*upstreamFetch, error) {
	headers := http.Header{}
	headers.Set("User-Agent", defaultUserAgent)
	resp, err := s.doFetch(ctx, cfg, requestURL, upstreamhttp.Request{
		Method:  methodOrGet(method),
		URL:     requestURL,
		Headers: headers,
		Auth:    cfg.Auth,
	})
	if err != nil {
		return nil, wrapError(err, "send pypi upstream request")
	}
	defer closeReadCloser(resp.Body, s.logger, "close pypi upstream response body")
	body, err := materializeHTTPBody(resp.Body)
	if err != nil {
		return nil, err
	}
	return &upstreamFetch{
		status:     resp.Status,
		headers:    resp.Headers,
		body:       body,
		requestURL: requestURL,
	}, nil
}

func (s *Service) doFetch(ctx context.Context, cfg config.UpstreamConfig, baseURL string, req upstreamhttp.Request) (*upstreamhttp.Response, error) {
	if s.client != nil {
		resp, err := upstreamhttp.RawDo(ctx, s.client, req)
		if err != nil {
			return nil, wrapError(err, "send pypi upstream raw request")
		}
		return resp, nil
	}
	client, err := s.clientFor(cfg, baseURL)
	if err != nil {
		return nil, err
	}
	resp, err := upstreamhttp.Do(ctx, client, req)
	if err != nil {
		return nil, wrapError(err, "send pypi upstream clientx request")
	}
	return resp, nil
}

func (s *Service) clientFor(cfg config.UpstreamConfig, baseURL string) (clienthttp.Client, error) {
	factory := s.factory
	client, err := upstreamhttp.NewClient(factory, cfg, baseURL, "pypi.clientx")
	if err != nil {
		return nil, wrapError(err, "create pypi upstream client")
	}
	return client, nil
}

func materializeHTTPBody(body io.ReadCloser) (io.ReadCloser, error) {
	materialized, err := spool.MaterializeReadCloser(body, "regimux-pypi-upstream-*")
	if err != nil {
		return nil, wrapError(err, "materialize pypi upstream body")
	}
	return materialized, nil
}

func urlWithQuery(rawURL, rawQuery string) string {
	rawQuery = strings.TrimPrefix(strings.TrimSpace(rawQuery), "?")
	if rawQuery == "" {
		return rawURL
	}
	if strings.Contains(rawURL, "?") {
		return rawURL + "&" + rawQuery
	}
	return rawURL + "?" + rawQuery
}
