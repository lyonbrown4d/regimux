package cache_test

import (
	"bytes"
	"net/http"
	"testing"
	"time"

	"github.com/lyonbrown4d/regimux/internal/cache/backend"
	"github.com/lyonbrown4d/regimux/internal/ecosystems/container/cache"
	"github.com/lyonbrown4d/regimux/internal/store/meta"
	"github.com/lyonbrown4d/regimux/internal/store/object"
)

func TestBlobProxyStreamAndCacheWaiterFallsBackToPassthroughAfterShortWait(t *testing.T) {
	fixture := newStreamWaiterTestFixture(t, []byte("slow cold blob transfer"))
	proxy := fixture.proxy(nil)
	owner := fixture.startOwner(t, proxy)

	waiterDone := make(chan blobGetResult, 1)
	go func() {
		result, err := proxy.Blobs().Get(t.Context(), fixture.request)
		waiterDone <- blobGetResult{result: result, err: err}
	}()
	assertStreamPassthrough(t, receiveBlobGetResult(t, waiterDone), fixture.body)
	fixture.assertUpstreamCalls(t, 2)
	fixture.assertOwnerBody(t, owner)
}

func TestBlobProxyDistributedStreamWaitFallsBackToPassthroughAfterShortWait(t *testing.T) {
	fixture := newStreamWaiterTestFixture(t, []byte("slow distributed cold blob transfer"))
	leases := newSharedLeaseBackend()
	owner := fixture.startOwner(t, fixture.proxy(leases))
	waiterProxy := fixture.proxy(leases)

	waiterDone := make(chan blobGetResult, 1)
	go func() {
		result, err := waiterProxy.Blobs().Get(t.Context(), fixture.request)
		waiterDone <- blobGetResult{result: result, err: err}
	}()
	assertStreamPassthrough(t, receiveBlobGetResult(t, waiterDone), fixture.body)
	fixture.assertUpstreamCalls(t, 2)
	fixture.assertOwnerBody(t, owner)
}

func TestBlobProxyPrewarmWaiterDoesNotUseStreamPassthrough(t *testing.T) {
	fixture := newStreamWaiterTestFixture(t, []byte("slow prewarm blob transfer"))
	proxy := fixture.proxy(nil)
	owner := fixture.startOwner(t, proxy)
	prewarmRequest := fixture.request
	prewarmRequest.Prewarm = true
	prewarmDone := make(chan blobGetResult, 1)
	go func() {
		result, err := proxy.Blobs().Get(t.Context(), prewarmRequest)
		prewarmDone <- blobGetResult{result: result, err: err}
	}()
	assertPrewarmWaits(t, prewarmDone, fixture.client)
	fixture.assertOwnerBody(t, owner)
	assertPrewarmCacheHit(t, receiveBlobGetResult(t, prewarmDone), fixture.body)
}

type streamWaiterTestFixture struct {
	body       []byte
	client     *streamWaiterRegistryClient
	streamBody *gatedStreamBody
	metadata   meta.Store
	objects    object.Store
	request    cache.BlobRequest
}

func newStreamWaiterTestFixture(t *testing.T, body []byte) streamWaiterTestFixture {
	t.Helper()
	digest := testDigestFor(body)
	streamBody := newGatedStreamBody(body)
	t.Cleanup(streamBody.Release)
	client := &streamWaiterRegistryClient{
		body:       body,
		digest:     digest,
		streamBody: streamBody,
		firstOpen:  make(chan struct{}),
	}
	metadata, objects := newTestStores(t)
	return streamWaiterTestFixture{
		body:       body,
		client:     client,
		streamBody: streamBody,
		metadata:   metadata,
		objects:    objects,
		request: cache.BlobRequest{
			UpstreamAlias: "hub",
			Repo:          "library/alpine",
			Digest:        digest,
			Method:        http.MethodGet,
		},
	}
}

func (f streamWaiterTestFixture) proxy(leases backend.Backend) *cache.Proxy {
	return newTestProxy(f.client, f.metadata, f.objects, leases, streamAndCacheConfig())
}

func (f streamWaiterTestFixture) startOwner(t *testing.T, proxy *cache.Proxy) *cache.BlobReadResult {
	t.Helper()
	owner, err := proxy.Blobs().Get(t.Context(), f.request)
	if err != nil {
		t.Fatalf("start stream owner: %v", err)
	}
	select {
	case <-f.client.firstOpen:
	case <-time.After(5 * time.Second):
		t.Fatal("stream owner did not open upstream blob")
	}
	return owner
}

func (f streamWaiterTestFixture) assertUpstreamCalls(t *testing.T, want int32) {
	t.Helper()
	if got := f.client.calls.Load(); got != want {
		t.Fatalf("upstream GET calls=%d, want %d", got, want)
	}
}

func (f streamWaiterTestFixture) assertOwnerBody(t *testing.T, owner *cache.BlobReadResult) {
	t.Helper()
	f.streamBody.Release()
	if got := readAndClose(t, owner.Reader); !bytes.Equal(got, f.body) {
		t.Fatalf("owner body=%q, want %q", got, f.body)
	}
}

func assertStreamPassthrough(t *testing.T, result blobGetResult, body []byte) {
	t.Helper()
	if result.err != nil {
		t.Fatalf("stream waiter blob get: %v", result.err)
	}
	if result.result.Cache != cache.CacheBypass || result.result.Status != http.StatusOK {
		t.Fatalf("waiter cache/status=%s/%d, want bypass/200", result.result.Cache, result.result.Status)
	}
	if got := readAndClose(t, result.result.Reader); !bytes.Equal(got, body) {
		t.Fatalf("waiter body=%q, want %q", got, body)
	}
}

func assertPrewarmWaits(t *testing.T, result <-chan blobGetResult, client *streamWaiterRegistryClient) {
	t.Helper()
	select {
	case got := <-result:
		t.Fatalf("prewarm escaped the in-progress fill: result=%#v err=%v", got.result, got.err)
	case <-time.After(400 * time.Millisecond):
	}
	if got := client.calls.Load(); got != 1 {
		t.Fatalf("upstream GET calls while prewarm waited=%d, want one", got)
	}
}

func assertPrewarmCacheHit(t *testing.T, result blobGetResult, body []byte) {
	t.Helper()
	if result.err != nil {
		t.Fatalf("prewarm blob get: %v", result.err)
	}
	if result.result.Cache != cache.CacheHit {
		t.Fatalf("prewarm cache status=%s, want hit", result.result.Cache)
	}
	if got := readAndClose(t, result.result.Reader); !bytes.Equal(got, body) {
		t.Fatalf("prewarm body=%q, want %q", got, body)
	}
}
