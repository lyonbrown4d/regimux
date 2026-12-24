package upstream

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/arcgolabs/clientx"
	retry "github.com/sethvargo/go-retry"
)

var errRetryableUpstreamStatus = errors.New("retryable upstream status")

func (c *Client) executeWithRetry(ctx context.Context, attempt *requestAttempt) (upstreamResponse, error) {
	backoff := upstreamRetryBackoff(attempt.runtime.config.HTTP.Retry)
	var lastErr error
	waiting := false
	logBackoff := func(retries uint64) (time.Duration, bool) {
		wait, stop := backoff(retries)
		if !stop {
			waiting = true
			c.logUpstreamRetry(ctx, *attempt, lastErr, wait)
		}
		return wait, stop
	}

	response, err := retry.DoValue(ctx, logBackoff, func(attemptCtx context.Context) (upstreamResponse, error) {
		waiting = false
		resp, requestErr := c.executeAttempt(attemptCtx, attempt)
		lastErr = requestErr
		if attempt.number >= attempt.total {
			return resp, requestErr
		}
		return retryUpstreamAttempt(resp, requestErr)
	})
	if attempt.number == 0 {
		// Preserve the client's cancellation error and attempt event when retry
		// skips its callback because the request was already canceled.
		return c.executeAttempt(ctx, attempt)
	}
	if waiting && ctx.Err() != nil {
		return upstreamResponse{}, wrapError(ctx.Err(), "wait upstream retry")
	}
	return response, wrapError(err, "retry upstream request")
}

func retryUpstreamAttempt(response upstreamResponse, err error) (upstreamResponse, error) {
	if err != nil {
		if isTransientTransportError(err) {
			return upstreamResponse{}, wrapError(retry.RetryableError(err), "retry upstream transport")
		}
		return upstreamResponse{}, err
	}
	if !shouldRetryUpstreamStatus(response.StatusCode) {
		return response, nil
	}
	if err := drainAndClose(response.Body); err != nil {
		return upstreamResponse{}, err
	}
	return upstreamResponse{}, wrapError(retry.RetryableError(errRetryableUpstreamStatus), "retry upstream response")
}

func maxUpstreamAttempts(cfg HTTPRetryConfig) int {
	if !cfg.Enabled {
		return 1
	}
	return max(1, cfg.MaxRetries+1)
}

func shouldRetryUpstreamStatus(status int) bool {
	return status == http.StatusTooManyRequests || status >= http.StatusInternalServerError
}

func isTransientTransportError(err error) bool {
	switch clientx.KindOf(err) {
	case clientx.ErrorKindTimeout, clientx.ErrorKindTemporary, clientx.ErrorKindConnRefused, clientx.ErrorKindDNS, clientx.ErrorKindNetwork:
		return true
	case clientx.ErrorKindUnknown, clientx.ErrorKindCanceled, clientx.ErrorKindTLS, clientx.ErrorKindClosed, clientx.ErrorKindCodec:
		return false
	default:
		return false
	}
}

func upstreamRetryBackoff(cfg HTTPRetryConfig) retry.Backoff {
	wait := cfg.WaitMin
	if wait <= 0 {
		wait = 100 * time.Millisecond
	}
	backoff := retry.NewExponential(wait)
	if cfg.WaitMax > 0 {
		backoff = retry.WithCappedDuration(cfg.WaitMax, backoff)
	}
	return backoff
}
