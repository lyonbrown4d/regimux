package npm_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/arcgolabs/httpx"
	stdadapter "github.com/arcgolabs/httpx/adapter/std"
	"github.com/lyonbrown4d/regimux/internal/ecosystems/npm"
)

func TestHTTPMetadataAcceptCacheVariants(t *testing.T) {
	const full = "application/json"
	const compact = "application/vnd.npm.install-v1+json"
	var fullCalls, compactCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		accept := r.Header.Get("Accept")
		switch accept {
		case full:
			fullCalls.Add(1)
		case compact:
			compactCalls.Add(1)
		default:
			t.Errorf("upstream Accept = %q", accept)
			w.WriteHeader(http.StatusNotAcceptable)
			return
		}
		w.Header().Set("Content-Type", accept)
		tarball := "http://" + r.Host + "/demo/-/demo-1.0.0.tgz"
		writeResponse(t, w, fmt.Sprintf(
			`{"variant":%q,"dist-tags":{"latest":"1.0.0"},"versions":{"1.0.0":{"dist":{"tarball":%q}}}}`,
			accept, tarball,
		))
	}))
	t.Cleanup(upstream.Close)
	service := newTestService(t.Context(), t, upstream.URL, 0)
	adapter := stdadapter.New(nil)
	server := httpx.New(httpx.WithAdapter(adapter))
	server.RegisterOnly(npm.NewEndpoint(service))
	proxy := httptest.NewServer(adapter.Router())
	t.Cleanup(proxy.Close)

	cases := []struct{ accept, media, cache string }{
		{compact + ", " + full + ";q=0.8, */*;q=0.1", compact, "miss"},
		{"", full, "miss"},
		{compact, compact, "hit"},
		{compact + ";q=0.4, " + full, full, "hit"},
		{compact + ";q=0, */*", full, "hit"},
	}
	for _, tc := range cases {
		t.Run(tc.accept, func(t *testing.T) {
			assertHTTPMetadataVariant(t, proxy, tc.accept, tc.media, tc.cache)
		})
	}
	if fullCalls.Load() != 1 || compactCalls.Load() != 1 {
		t.Fatalf("upstream calls: full=%d compact=%d, want one each", fullCalls.Load(), compactCalls.Load())
	}
}

func assertHTTPMetadataVariant(t *testing.T, proxy *httptest.Server, accept, media, cache string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, proxy.URL+"/npm/npmjs/demo", http.NoBody)
	requireNoError(t, "create npm metadata request", err)
	req.Header.Set("Accept", accept)
	resp, err := proxy.Client().Do(req)
	requireNoError(t, "request npm metadata", err)
	defer closeTestBody(t, resp.Body)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != media ||
		resp.Header.Get("Vary") != "Accept" || resp.Header.Get("X-Mirror-Cache") != cache {
		t.Fatalf("metadata response = %d %v", resp.StatusCode, resp.Header)
	}
	var doc map[string]any
	requireNoError(t, "decode npm metadata", json.NewDecoder(resp.Body).Decode(&doc))
	tags, ok := doc["dist-tags"].(map[string]any)
	if !ok || doc["variant"] != media || tags["latest"] != "1.0.0" {
		t.Fatalf("unexpected metadata: %v", doc)
	}
	assertTarball(t, doc, "1.0.0", "/npm/npmjs/demo/-/demo-1.0.0.tgz")
}
