package dist

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lyonbrown4d/regimux/internal/ecosystem"
	"github.com/lyonbrown4d/regimux/internal/events"
)

const distFetchOperation = "dist.fetch"

type upstreamCandidateAttempt struct {
	route    Route
	endpoint string
	method   string
	index    int
	count    int
	status   int
	duration time.Duration
	err      error
	failover bool
}

func (s *Service) observeUpstreamAttempt(ctx context.Context, attempt upstreamCandidateAttempt) {
	path := attempt.route.UpstreamTail
	if end := strings.IndexAny(path, "?#"); end >= 0 {
		path = path[:end]
	}
	request := events.UpstreamRequest{
		Alias:     ecosystem.ScopedAlias(ecosystem.Dist, attempt.route.Alias),
		Operation: distFetchOperation,
		Registry:  distEndpointHost(attempt.endpoint),
		Method:    attempt.method,
		Path:      path,
		Status:    attempt.status,
		Attempts:  1,
		Duration:  attempt.duration,
		Size:      -1,
		Error:     distAttemptReason(attempt.status, attempt.err),
	}
	level := slog.LevelDebug
	// A missing artifact is routine unless it advances the candidate loop.
	if attempt.failover || attempt.err != nil || (request.Error != "" && attempt.status != http.StatusNotFound) {
		level = slog.LevelWarn
	}
	failoverReason := ""
	if attempt.failover {
		failoverReason = request.Error
	}
	s.logger.LogAttrs(ctx, level, "dist upstream candidate attempted",
		slog.String("alias", request.Alias), slog.String("operation", request.Operation),
		slog.String("registry", request.Registry), slog.String("method", request.Method), slog.String("path", request.Path),
		slog.Int("attempt", attempt.index), slog.Int("candidate_count", attempt.count), slog.Int("status", request.Status),
		slog.Duration("duration", request.Duration), slog.String("error_kind", request.Error),
		slog.String("failover_reason", failoverReason),
	)
	s.publishUpstreamEvent(ctx, request)
	if attempt.failover {
		s.publishUpstreamEvent(ctx, events.UpstreamFailover{
			Alias: request.Alias, Operation: request.Operation, Registry: request.Registry,
			Error: failoverReason, HasNext: true,
		})
	}
}

func (s *Service) publishUpstreamEvent(ctx context.Context, event events.Event) {
	if err := events.Publish(ctx, s.events, event); err != nil {
		s.logger.DebugContext(ctx, "publish dist upstream event failed", "event", event.Name())
	}
}

func distEndpointHost(endpoint string) string {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Host == "" {
		return "unknown"
	}
	return parsed.Host
}

func distAttemptReason(status int, err error) string {
	if err == nil {
		if status >= http.StatusBadRequest {
			return "http_status_" + strconv.Itoa(status)
		}
		return ""
	}
	if _, timedOut := errors.AsType[distHeaderTimeout](err); timedOut || errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	if networkErr, ok := errors.AsType[net.Error](err); ok {
		if networkErr.Timeout() {
			return "timeout"
		}
		return "network"
	}
	if status != 0 {
		return "transfer_failed"
	}
	return "request_failed"
}

// distHeaderTimeout keeps the original error chain and distinguishes the local
// header timer from cancellation of the caller's context.
type distHeaderTimeout struct{ error }

func (e distHeaderTimeout) Unwrap() error { return e.error }
