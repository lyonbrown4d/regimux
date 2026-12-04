package cache

import (
	"context"
	"io"
	"net/http"
	"strconv"

	"github.com/lyonbrown4d/regimux/internal/ecosystem"
	"github.com/lyonbrown4d/regimux/internal/store/object"
	"github.com/samber/oops"
)

type CacheStatus string

const (
	CacheBypass CacheStatus = "bypass"
	CacheHit    CacheStatus = "hit"
	CacheMiss   CacheStatus = "miss"
	CacheStale  CacheStatus = "stale"
)

type ManifestService interface {
	Get(ctx context.Context, req ManifestRequest) (*CachedManifest, error)
}

// ManifestPreparer separates payload preparation from synchronous bookkeeping.
// Call the returned completion after releasing payload admission, before replying.
type ManifestPreparer interface {
	Prepare(ctx context.Context, req ManifestRequest) (*CachedManifest, ManifestCompletion, error)
}

type ManifestCompletion interface {
	Finalize(ctx context.Context) error
	CompleteResponse(ctx context.Context) error
}

type ManifestRefresher interface {
	Refresh(ctx context.Context, req ManifestRequest) (*CachedManifest, error)
}

type PackageCacheInvalidator interface {
	InvalidatePackageCache(ctx context.Context, group ecosystem.CacheCleanupGroup) error
}

type BlobService interface {
	Get(ctx context.Context, req BlobRequest) (*BlobReadResult, error)
}

type TagService interface {
	List(ctx context.Context, req TagRequest) (*TagsResult, error)
}

type ReferrerService interface {
	Get(ctx context.Context, req ReferrerRequest) (*ReferrersResult, error)
}

type ManifestRequest struct {
	UpstreamAlias  string
	Repo           string
	Reference      string
	Accept         string
	Method         string
	SkipPullRecord bool
	deferMetadata  bool
}

type CachedManifest struct {
	Digest           string
	MediaType        string
	Size             int64
	Body             []byte
	Headers          http.Header
	Cache            CacheStatus
	preparedMetadata *preparedManifestMetadata
}

func (m CachedManifest) SizeString() string {
	return strconv.FormatInt(m.Size, 10)
}

type BlobRequest struct {
	UpstreamAlias string
	Repo          string
	Digest        string
	Range         *object.HTTPRange
	Method        string
	Prewarm       bool
}

type BlobReadResult struct {
	Reader  io.ReadCloser
	Digest  string
	Size    int64
	Range   *object.HTTPRange
	Status  int
	Headers http.Header
	Cache   CacheStatus
}

type TagRequest struct {
	UpstreamAlias string
	Repo          string
	N             string
	Last          string
}

type TagsResult struct {
	Body    []byte
	Headers http.Header
	Cache   CacheStatus
}

type ReferrerRequest struct {
	UpstreamAlias string
	Repo          string
	Digest        string
}

type ReferrersResult struct {
	Body      []byte
	MediaType string
	Headers   http.Header
	Cache     CacheStatus
}

func ValidateRouteParts(alias, repo string) error {
	if alias == "" {
		return oops.In("cache").Errorf("upstream alias is required")
	}
	if repo == "" {
		return oops.In("cache").Errorf("repository is required")
	}
	return nil
}
