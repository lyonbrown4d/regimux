package dist

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	clienthttp "github.com/arcgolabs/clientx/http"
	"github.com/lyonbrown4d/regimux/internal/config"
	"github.com/lyonbrown4d/regimux/internal/ecosystem"
	"github.com/lyonbrown4d/regimux/internal/spool"
	"github.com/lyonbrown4d/regimux/internal/transfer"
	"github.com/lyonbrown4d/regimux/internal/upstreamhttp"
)

func (s *Service) fetch(ctx context.Context, cfg config.UpstreamConfig, requestRoute Route, req Request) (*upstreamFetch, error) {
	endpoints := ecosystem.UpstreamEndpoints(ctx, s.metadata, ecosystem.Dist, requestRoute.Alias, cfg)
	var lastErr error
	for i, endpoint := range endpoints {
		requestURL := strings.TrimRight(endpoint, "/") + "/" + strings.TrimLeft(requestRoute.UpstreamTail, "/")
		hasNext := i+1 < len(endpoints)
		started := time.Now()
		resp, status, err := s.fetchURL(ctx, cfg, endpoint, requestURL, req, hasNext)
		failover := hasNext && ctx.Err() == nil && (err != nil || ecosystem.CanFallbackMirrorStatus(cfg, endpoint, resp.status))
		s.observeUpstreamAttempt(ctx, upstreamCandidateAttempt{
			route: requestRoute, endpoint: endpoint, method: methodOrGet(req.Method),
			index: i + 1, count: len(endpoints), status: status, duration: time.Since(started),
			err: err, failover: failover,
		})
		if ctx.Err() != nil {
			if resp != nil {
				s.closeFetchBody(ctx, resp.body, "close canceled dist upstream response failed")
			}
			return nil, wrapError(ctx.Err(), "fetch dist upstream")
		}
		if err == nil {
			if failover {
				continue
			}
			return resp, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("no dist upstream endpoint is configured")
	}
	return nil, wrapError(lastErr, "fetch dist upstream")
}

// fetchURL returns the upstream status separately from the locally selected range status.
func (s *Service) fetchURL(ctx context.Context, cfg config.UpstreamConfig, endpoint, requestURL string, distReq Request, hasNext bool) (*upstreamFetch, int, error) {
	transferCtx, cancel := context.WithCancel(ctx)
	resp, err := s.fetchDistAttempt(transferCtx, cfg, requestURL, distReq)
	if err != nil {
		cancel()
		return nil, 0, wrapError(err, "send dist upstream request")
	}
	if hasNext && ecosystem.CanFallbackMirrorStatus(cfg, endpoint, resp.Status) {
		// Decide failover from the headers before an error body can stall the request.
		cancel()
		s.closeFetchBody(ctx, resp.Body, "close fallback dist upstream body failed")
		return &upstreamFetch{status: resp.Status}, resp.Status, nil
	}
	resp.Body = transfer.CancelOnClose(s.recoverDistHTTP(transferCtx, cfg, requestURL, distReq, resp), cancel)
	defer s.closeFetchBody(ctx, resp.Body, "close dist upstream response body failed")
	if resp.Status == http.StatusPartialContent && !transfer.MatchesIfRange(distReq.IfRange, resp.Headers) {
		distReq.Range, distReq.IfRange = "", ""
		s.closeFetchBody(ctx, resp.Body, "close dist mismatched If-Range response failed")
		return s.fetchURL(ctx, cfg, endpoint, requestURL, distReq, hasNext)
	}
	body, err := materializeHTTPBody(resp.Body)
	if err != nil {
		return nil, resp.Status, err
	}
	fetched, err := selectDistRange(distReq, resp, body)
	return fetched, resp.Status, err
}

func (s *Service) closeFetchBody(ctx context.Context, body io.ReadCloser, message string) {
	if body == nil || body == http.NoBody {
		return
	}
	if err := body.Close(); err != nil {
		s.logger.WarnContext(ctx, message, "error_kind", distAttemptReason(0, err))
	}
}

func (s *Service) doFetch(ctx context.Context, cfg config.UpstreamConfig, baseURL string, req upstreamhttp.Request) (*upstreamhttp.Response, error) {
	if s.client != nil {
		resp, err := upstreamhttp.RawDo(ctx, s.client, req)
		if err != nil {
			return nil, wrapError(err, "send dist upstream raw request")
		}
		return resp, nil
	}
	client, err := s.clientFor(cfg, baseURL)
	if err != nil {
		return nil, err
	}
	resp, err := upstreamhttp.Do(ctx, client, req)
	if err != nil {
		return nil, wrapError(err, "send dist upstream clientx request")
	}
	return resp, nil
}

func (s *Service) clientFor(cfg config.UpstreamConfig, baseURL string) (clienthttp.Client, error) {
	factory := s.factory
	client, err := upstreamhttp.NewClient(factory, cfg, baseURL, "dist.clientx")
	if err != nil {
		return nil, wrapError(err, "create dist upstream client")
	}
	return client, nil
}

func materializeHTTPBody(body io.ReadCloser) (io.ReadCloser, error) {
	materialized, err := spool.MaterializeReadCloser(body, "regimux-dist-upstream-*")
	if err != nil {
		return nil, wrapError(err, "materialize dist upstream body")
	}
	return materialized, nil
}
