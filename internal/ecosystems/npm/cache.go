package npm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/lyonbrown4d/regimux/internal/artifactcache"
	"github.com/samber/oops"
)

const npmMetadataFormat = "npm:3"

func metadataPublicURLFingerprint(publicURL string) string {
	digest := sha256.Sum256([]byte(publicURL))
	return hex.EncodeToString(digest[:])
}

func metadataFormatForPublicURL(publicURL string) string {
	return npmMetadataFormat + ":" + metadataPublicURLFingerprint(publicURL)
}

func (s *Service) cached(ctx context.Context, requestRoute route, publicURL string) (storedResponse, bool, error) {
	if s.cache == nil {
		return storedResponse{}, false, nil
	}
	entry, ok, err := s.cache.Get(ctx, artifactKey(requestRoute))
	if err != nil {
		return storedResponse{}, false, wrapError(err, "lookup cached npm artifact")
	}
	if !ok {
		return storedResponse{}, false, nil
	}
	if requestRoute.Kind == routeMetadata && entry.Headers.Get("X-Regimux-Metadata-Format") != metadataFormatForPublicURL(publicURL) {
		closeReadCloser(entry.Body, s.logger, "close incompatible cached npm metadata")
		return storedResponse{}, false, nil
	}
	return storedResponse{
		digest:  entry.Digest,
		size:    entry.Size,
		headers: entry.Headers,
		body:    entry.Body,
		expired: entry.Expired,
	}, true, nil
}

func metadataFillKey(requestRoute route, publicURL string) artifactcache.Key {
	key := artifactKey(requestRoute)
	if requestRoute.Kind == routeMetadata {
		key.Reference += ":public-url:" + metadataPublicURLFingerprint(publicURL)
	}
	return key
}

func (s *Service) store(ctx context.Context, requestRoute route, fetched *upstreamFetch) (storedResponse, error) {
	if s.cache == nil {
		return storedResponse{}, oops.In("npm").Errorf("npm proxy cache store is not configured")
	}
	if fetched == nil || fetched.body == nil {
		return storedResponse{}, oops.In("npm").Errorf("npm upstream body is empty")
	}
	defer closeReadCloser(fetched.body, s.logger, "close npm upstream body")
	entry, err := s.cache.Put(ctx, artifactcache.PutRequest{
		Key:         artifactKey(requestRoute),
		AcceptKey:   ecosystemNPM,
		Body:        fetched.body,
		Headers:     fetched.headers,
		ContentType: contentType(requestRoute, fetched.headers),
		TTL:         routeTTL(requestRoute, requestRoute.MetadataTTL),
	})
	if err != nil {
		return storedResponse{}, wrapError(err, "store npm artifact")
	}
	return storedResponse{
		digest:  entry.Digest,
		size:    entry.Size,
		headers: entry.Headers,
		body:    entry.Body,
	}, nil
}

func artifactKey(requestRoute route) artifactcache.Key {
	reference := requestRoute.Reference
	if requestRoute.Kind == routeMetadata && requestRoute.MetadataAccept == installV1MediaType {
		reference = compactMetadataRef
	}
	return artifactcache.Key{
		Alias:      requestRoute.Alias,
		Repository: requestRoute.Package,
		Reference:  reference,
	}
}
