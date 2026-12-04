package cache

import (
	"context"
	"errors"
	"time"

	"github.com/lyonbrown4d/regimux/internal/cache/backend"
	"github.com/lyonbrown4d/regimux/internal/ecosystems/container/upstream"
)

const blobStreamWaitTimeout = 250 * time.Millisecond

var errBlobStreamWaitExpired = errors.New("streamed blob cache fill wait expired")

func (p blobProxy) fetchFullStreamAndStore(ctx context.Context, req BlobRequest) (*BlobReadResult, error) {
	key := blobFillCacheKey(req.Digest)
	attempt := blobFillAttempt{ctx: ctx, req: req, key: key, waitDeadline: time.Now().Add(blobStreamWaitTimeout)}
	for {
		fill, owner := p.fills.Begin(key)
		attempt.fill = fill
		if owner {
			result, retry, err := p.fetchFullStreamAndStoreLocalOwner(attempt)
			if err != nil || !retry {
				return result, err
			}
			continue
		}
		result, retry, err := p.waitForStreamedFullBlob(attempt)
		if err != nil || !retry {
			return result, err
		}
	}
}

func (p blobProxy) waitForStreamedFullBlob(attempt blobFillAttempt) (*BlobReadResult, bool, error) {
	var timedOut bool
	var waitErr error
	if attempt.req.Prewarm {
		waitErr = attempt.fill.Wait(attempt.ctx)
	} else {
		timedOut, waitErr = waitForBlobStreamFill(attempt.ctx, attempt)
	}
	if timedOut {
		return p.fetchStreamWaitFallback(attempt, false)
	}
	if waitErr != nil {
		if ctxErr := attempt.ctx.Err(); ctxErr != nil {
			return nil, false, wrapError(ctxErr, "wait for streamed blob cache fill")
		}
		p.logBlobStreamCacheError(attempt.ctx, attempt.req, "streamed blob cache fill failed; retrying blob fetch", waitErr)
		p.publishStreamCacheFallback(attempt.ctx, attempt.req, "stream_fill_failed_retry")
		return nil, true, nil
	}
	return p.resultAfterStreamFill(attempt)
}

func (p blobProxy) resultAfterStreamFill(attempt blobFillAttempt) (*BlobReadResult, bool, error) {
	if cached, ok, err := p.lookupFullStreamCache(attempt.ctx, attempt.req); err != nil || ok {
		return cached, false, err
	}
	p.logBlobLookupSkip(attempt.ctx, attempt.req, "streamed_blob_fill_completed_without_object")
	p.publishStreamCacheFallback(attempt.ctx, attempt.req, "stream_fill_missing_object_retry")
	return nil, true, nil
}

func (p blobProxy) fetchFullStreamAndStoreLocalOwner(attempt blobFillAttempt) (*BlobReadResult, bool, error) {
	for {
		lease, owner := p.acquireBlobFillLease(attempt.ctx, attempt.req)
		if !owner {
			result, retry, err := p.waitForLeaseOrFallback(attempt)
			if err != nil || !retry {
				return result, false, err
			}
			continue
		}
		return p.fetchStreamWithLease(attempt, lease)
	}
}

func (p blobProxy) waitForLeaseOrFallback(attempt blobFillAttempt) (*BlobReadResult, bool, error) {
	timedOut, err := p.waitForBlobFillLeaseOwner(attempt)
	if err != nil {
		return nil, false, err
	}
	if timedOut {
		return p.fetchStreamWaitFallback(attempt, true)
	}
	return nil, true, nil
}

func (p blobProxy) fetchStreamWithLease(attempt blobFillAttempt, lease backend.Lease) (*BlobReadResult, bool, error) {
	if cached, ok, err := p.lookupAfterBlobFillLease(attempt, lease); err != nil || ok {
		return cached, false, err
	}
	return p.fetchFullStreamAndStoreOwner(blobFillOwner{blobFillAttempt: attempt, lease: lease})
}

func (p blobProxy) fetchStreamWaitFallback(attempt blobFillAttempt, finishFill bool) (*BlobReadResult, bool, error) {
	if cached, ok, err := p.lookupFullStreamCache(attempt.ctx, attempt.req); err != nil || ok {
		if finishFill {
			p.fills.Finish(attempt.key, attempt.fill, err)
		}
		return cached, false, err
	}
	if finishFill {
		p.fills.Finish(attempt.key, attempt.fill, errBlobStreamWaitExpired)
	}
	result, err := p.fetchStreamWaitPassthrough(attempt.ctx, attempt.req)
	return result, false, err
}

func (p blobProxy) waitForBlobFillLeaseOwner(attempt blobFillAttempt) (bool, error) {
	if attempt.req.Prewarm {
		if err := waitForBlobFillLeasePoll(attempt.ctx); err != nil {
			p.fills.Finish(attempt.key, attempt.fill, err)
			return false, err
		}
		return false, nil
	}
	remaining := time.Until(blobStreamWaitDeadline(attempt))
	if remaining <= 0 {
		return true, nil
	}
	timer := time.NewTimer(min(blobFillLeasePollInterval, remaining))
	defer timer.Stop()
	select {
	case <-attempt.ctx.Done():
		p.fills.Finish(attempt.key, attempt.fill, attempt.ctx.Err())
		return false, wrapError(attempt.ctx.Err(), "wait for distributed blob fill")
	case <-timer.C:
		return time.Until(blobStreamWaitDeadline(attempt)) <= 0, nil
	}
}

func (p blobProxy) lookupAfterBlobFillLease(attempt blobFillAttempt, lease backend.Lease) (*BlobReadResult, bool, error) {
	cached, ok, err := p.lookupFullStreamCache(attempt.ctx, attempt.req)
	if err == nil && !ok {
		return nil, false, nil
	}
	p.releaseBlobFillLease(attempt.ctx, attempt.req, lease)
	p.fills.Finish(attempt.key, attempt.fill, err)
	return cached, true, err
}

func (p blobProxy) fetchFullStreamAndStoreOwner(owner blobFillOwner) (*BlobReadResult, bool, error) {
	releaseLease := p.startBlobFillLease(owner.ctx, owner.req, owner.lease)
	resp, err := p.client.GetBlob(owner.ctx, upstream.GetBlobRequest{
		UpstreamAlias: owner.req.UpstreamAlias,
		Repo:          owner.req.Repo,
		Digest:        owner.req.Digest,
		Method:        owner.req.Method,
	})
	if err != nil {
		releaseLease()
		p.fills.Finish(owner.key, owner.fill, err)
		return nil, false, wrapError(err, "stream blob from upstream")
	}
	if err := validateStoredBlobDigest(owner.req.Digest, resp.Digest); err != nil {
		releaseLease()
		p.fills.Finish(owner.key, owner.fill, err)
		if closeErr := closeHTTPBody(resp.Body, "blob stream response body"); closeErr != nil {
			return nil, false, joinError("close blob stream after digest mismatch", err, closeErr)
		}
		return nil, false, err
	}

	mediaType := contentTypeFromHeader(resp.Headers)
	reader := p.streamBlobToCache(owner.ctx, owner.req, resp, mediaType, func(err error) {
		releaseLease()
		p.fills.Finish(owner.key, owner.fill, err)
	})
	p.logBlobCacheHit(owner.ctx, owner.req, "stream_and_cache_full")
	return &BlobReadResult{
		Reader:  reader,
		Digest:  resp.Digest,
		Size:    resp.Size,
		Status:  resp.StatusCode,
		Headers: resp.Headers,
		Cache:   CacheMiss,
	}, false, nil
}

func (p blobProxy) fetchStreamWaitPassthrough(ctx context.Context, req BlobRequest) (*BlobReadResult, error) {
	if p.openFallbackGate == nil {
		return nil, errors.New("streamed blob passthrough gate unavailable")
	}
	waitCtx, cancel := context.WithTimeout(ctx, blobStreamWaitTimeout)
	release, err := p.acquireOpenFallback(waitCtx)
	cancel()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, wrapError(ctxErr, "wait for streamed blob passthrough")
		}
		return nil, wrapError(err, "wait for streamed blob passthrough permit")
	}

	if ctxErr := ctx.Err(); ctxErr != nil {
		release()
		return nil, wrapError(ctxErr, "fetch streamed blob passthrough")
	}
	p.logBlobStreamCacheError(ctx, req, "streamed blob cache fill wait expired; fetching upstream passthrough", errBlobStreamWaitExpired)
	p.publishStreamCacheFallback(ctx, req, "stream_fill_wait_expired")
	result, err := p.fetchPassthrough(ctx, req)
	if err != nil {
		release()
		return nil, err
	}
	return wrapBlobOpenFallback(ctx, req, result, release)
}

func blobStreamWaitDeadline(attempt blobFillAttempt) time.Time {
	if !attempt.waitDeadline.IsZero() {
		return attempt.waitDeadline
	}
	return time.Now().Add(blobStreamWaitTimeout)
}

func waitForBlobStreamFill(ctx context.Context, attempt blobFillAttempt) (bool, error) {
	deadline := blobStreamWaitDeadline(attempt)
	waitCtx, cancel := context.WithDeadline(ctx, deadline)
	err := attempt.fill.Wait(waitCtx)
	cancel()
	if err == nil {
		return false, nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return false, wrapError(ctxErr, "wait for streamed blob cache fill")
	}
	if errors.Is(err, errBlobStreamWaitExpired) {
		return true, nil
	}
	if time.Until(deadline) <= 0 {
		return true, nil
	}
	return false, wrapError(err, "wait for streamed blob cache fill")
}

func (p blobProxy) lookupFullStreamCache(ctx context.Context, req BlobRequest) (*BlobReadResult, bool, error) {
	if cached, ok, err := p.lookupSmallBlobCache(ctx, req); err != nil || ok {
		return cached, ok, err
	}
	return p.lookup(ctx, req)
}
