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
	"github.com/lyonbrown4d/regimux/internal/transfer"
	"github.com/lyonbrown4d/regimux/internal/upstreamhttp"
)

func (s *Service) fetch(ctx context.Context, cfg config.UpstreamConfig, requestRoute Route, req Request) (*upstreamFetch, error) {
	endpoints := ecosystem.UpstreamEndpoints(ctx, s.metadata, ecosystem.Dist, requestRoute.Alias, cfg)
	var lastErr error
	for i, endpoint := range endpoints {
		resp, failover, err := s.fetchCandidate(ctx, cfg, req, upstreamCandidateAttempt{
			route: requestRoute, endpoint: endpoint, method: methodOrGet(req.Method),
			index: i + 1, count: len(endpoints),
		})
		if ctx.Err() != nil {
			if resp != nil {
				s.closeFetchBody(ctx, resp.body, "close canceled dist upstream response failed")
			}
			return nil, wrapError(ctx.Err(), "fetch dist upstream")
		}
		switch {
		case err != nil:
			lastErr = err
		case !failover:
			return resp, nil
		}
	}
	if lastErr == nil {
		lastErr = errors.New("no dist upstream endpoint is configured")
	}
	return nil, wrapError(lastErr, "fetch dist upstream")
}

func (s *Service) fetchCandidate(ctx context.Context, cfg config.UpstreamConfig, req Request, attempt upstreamCandidateAttempt) (*upstreamFetch, bool, error) {
	requestURL := strings.TrimRight(attempt.endpoint, "/") + "/" + strings.TrimLeft(attempt.route.UpstreamTail, "/")
	hasNext := attempt.index < attempt.count
	started := time.Now()
	resp, status, err := s.fetchURL(ctx, cfg, attempt.endpoint, requestURL, req, hasNext)
	attempt.status = status
	attempt.duration = time.Since(started)
	attempt.err = err
	attempt.failover = hasNext && ctx.Err() == nil && (err != nil || ecosystem.CanFallbackMirrorStatus(cfg, attempt.endpoint, resp.status))
	s.observeUpstreamAttempt(ctx, attempt)
	return resp, attempt.failover, err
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
	body, err := resp.MaterializeBody(resp.Body, "regimux-dist-upstream-*")
	if err != nil {
		return nil, resp.Status, wrapError(err, "materialize dist upstream body")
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
