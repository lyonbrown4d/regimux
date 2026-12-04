package cache

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"golang.org/x/sync/semaphore"
)

func TestStreamWaitPassthroughGateWaitIsBounded(t *testing.T) {
	gate := semaphore.NewWeighted(blobOpenFallbackConcurrency)
	if err := gate.Acquire(t.Context(), blobOpenFallbackConcurrency); err != nil {
		t.Fatal(err)
	}
	defer gate.Release(blobOpenFallbackConcurrency)
	proxy := blobProxy{openFallbackGate: gate}
	started := time.Now()
	_, err := proxy.fetchStreamWaitPassthrough(t.Context(), BlobRequest{Method: http.MethodGet})
	if err == nil {
		t.Fatal("passthrough succeeded without an available gate permit")
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("saturated passthrough gate waited %s, want at most one second", elapsed)
	}
}

func TestStreamWaitPassthroughGateHonorsCallerContext(t *testing.T) {
	gate := semaphore.NewWeighted(blobOpenFallbackConcurrency)
	if err := gate.Acquire(t.Context(), blobOpenFallbackConcurrency); err != nil {
		t.Fatal(err)
	}
	defer gate.Release(blobOpenFallbackConcurrency)
	proxy := blobProxy{openFallbackGate: gate}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	_, err := proxy.fetchStreamWaitPassthrough(ctx, BlobRequest{Method: http.MethodGet})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("passthrough error=%v, want caller deadline", err)
	}
}
