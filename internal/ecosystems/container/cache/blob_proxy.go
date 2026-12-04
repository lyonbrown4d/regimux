package cache

import (
	"bytes"
	"context"
	"io"
	"net/http"

	"github.com/lyonbrown4d/regimux/internal/ecosystems/container/upstream"
)

func (p blobProxy) Get(ctx context.Context, req BlobRequest) (*BlobReadResult, error) {
	if req.Method == http.MethodHead {
		req.Range = nil
	}
	if err := ValidateRouteParts(req.UpstreamAlias, req.Repo); err != nil {
		return nil, err
	}
	if cached, ok, err := p.lookupSmallBlobCache(ctx, req); err != nil || ok {
		return p.withCacheAccess(ctx, req, cached, err)
	}
	if cached, ok, err := p.lookup(ctx, req); err != nil || ok {
		cached, err = p.fallbackAfterStoredObjectOpenError(ctx, req, cached, err)
		return p.withCacheAccess(ctx, req, cached, err)
	}

	if p.shouldStreamAndCache(req) {
		result, err := p.fetchStreamAndStore(ctx, req)
		result, err = p.fallbackAfterStoredObjectOpenError(ctx, req, result, err)
		return p.withCacheAccess(ctx, req, result, err)
	}

	if p.shouldBypassStore(req) {
		result, err := p.fetchPassthrough(ctx, req)
		return p.withCacheAccess(ctx, req, result, err)
	}
	result, err := p.fetchStored(ctx, req)
	result, err = p.fallbackAfterStoredObjectOpenError(ctx, req, result, err)
	return p.withCacheAccess(ctx, req, result, err)
}

func (p blobProxy) withCacheAccess(ctx context.Context, req BlobRequest, result *BlobReadResult, err error) (*BlobReadResult, error) {
	if result != nil {
		p.publishCacheAccess(ctx, req, result.Cache)
	}
	return result, err
}

func (p blobProxy) shouldBypassStore(req BlobRequest) bool {
	return p.metadata == nil || p.objects == nil || req.Method == http.MethodHead
}

func (p blobProxy) shouldStreamAndCache(req BlobRequest) bool {
	return p.streamAndCache &&
		req.Method != http.MethodHead &&
		p.metadata != nil &&
		p.objects != nil
}

func (p blobProxy) fetchStored(ctx context.Context, req BlobRequest) (*BlobReadResult, error) {
	key := blobFillCacheKey(req.Digest)
	if p.group == nil {
		return p.fetchAndOpenStored(ctx, req)
	}

	filled, err, _ := p.group.DoContext(ctx, key, func(sharedCtx context.Context) (bool, error) {
		return p.ensureStored(sharedCtx, req)
	})
	if err != nil {
		return nil, wrapError(err, "coalesce blob request")
	}
	status := CacheHit
	if filled {
		status = CacheMiss
	}
	return p.openStored(ctx, req, status)
}

func (p blobProxy) fetchStreamAndStore(ctx context.Context, req BlobRequest) (*BlobReadResult, error) {
	if req.Range != nil {
		return p.fetchRangeStream(ctx, req)
	}
	return p.fetchFullStreamAndStore(ctx, req)
}

func (p blobProxy) fetchRangeStream(ctx context.Context, req BlobRequest) (*BlobReadResult, error) {
	p.logBlobCacheHit(ctx, req, "stream_and_cache_range_fill")
	p.publishStreamCacheFallback(ctx, req, "range_request")
	return p.fetchStored(ctx, req)
}

func blobFillCacheKey(digest string) string {
	return "blob:" + digest
}

func (p blobProxy) fetchAndOpenStored(ctx context.Context, req BlobRequest) (*BlobReadResult, error) {
	filled, err := p.ensureStored(ctx, req)
	if err != nil {
		return nil, err
	}
	status := CacheHit
	if filled {
		status = CacheMiss
	}
	return p.openStored(ctx, req, status)
}

func (p blobProxy) ensureStored(ctx context.Context, req BlobRequest) (bool, error) {
	if err := p.waitForOngoingStreamedFill(ctx, req); err != nil {
		return false, err
	}
	return p.ensureStoredWithLease(ctx, req)
}

func (p blobProxy) waitForOngoingStreamedFill(ctx context.Context, req BlobRequest) error {
	fill, ok := p.fills.Current(blobFillCacheKey(req.Digest))
	if !ok {
		return nil
	}
	if err := fill.Wait(ctx); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return wrapError(ctxErr, "wait for streamed blob cache fill")
		}
		p.logBlobStreamCacheError(ctx, req, "streamed blob cache fill failed; falling back to direct blob storage", err)
		p.publishStreamCacheFallback(ctx, req, "stream_fill_failed_direct_storage")
	}
	return nil
}

func (p blobProxy) ensureStoredWithLease(ctx context.Context, req BlobRequest) (bool, error) {
	for {
		lease, owner := p.acquireBlobFillLease(ctx, req)
		if !owner {
			if err := waitForBlobFillLeasePoll(ctx); err != nil {
				return false, err
			}
			continue
		}

		if _, ok, err := p.lookup(ctx, BlobRequest{
			UpstreamAlias: req.UpstreamAlias,
			Repo:          req.Repo,
			Digest:        req.Digest,
			Method:        http.MethodHead,
		}); err != nil || ok {
			p.releaseBlobFillLease(ctx, req, lease)
			return false, err
		}
		releaseLease := p.startBlobFillLease(ctx, req, lease)
		err := p.fetchAndStore(ctx, req)
		releaseLease()
		return true, err
	}
}

func (p blobProxy) fetchPassthrough(ctx context.Context, req BlobRequest) (*BlobReadResult, error) {
	resp, err := p.client.GetBlob(ctx, upstream.GetBlobRequest{
		UpstreamAlias: req.UpstreamAlias,
		Repo:          req.Repo,
		Digest:        req.Digest,
		Range:         req.Range,
		Method:        req.Method,
	})
	if err != nil {
		return nil, wrapError(err, "fetch blob from upstream")
	}

	reader := resp.Body
	if req.Method == http.MethodHead {
		if err := closeHTTPBody(resp.Body, "blob response body"); err != nil {
			return nil, err
		}
		reader = io.NopCloser(bytes.NewReader(nil))
	}
	return rangedBlobPassthrough(req, resp, reader)
}
