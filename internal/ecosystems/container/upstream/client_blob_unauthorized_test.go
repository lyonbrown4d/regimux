package upstream_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/lyonbrown4d/regimux/internal/ecosystems/container/upstream"
	"github.com/lyonbrown4d/regimux/pkg/distribution"
	"github.com/opencontainers/go-digest"
)

func TestPublicBlobMirrorUnauthorizedContinues(t *testing.T) {
	for _, test := range []struct {
		name     string
		parallel bool
		bearer   bool
	}{
		{name: "sequential"},
		{name: "parallel", parallel: true},
		{name: "anonymous bearer retry", bearer: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			const body = "healthy mirror"
			wantDigest := digest.FromString(body).String()
			started := make(chan struct{})
			canceled := make(chan struct{})
			token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				writeString(t, w, `{"token":"anonymous-token"}`)
			}))
			t.Cleanup(token.Close)
			denied := httptest.NewServer(unauthorizedBlobMirrorHandler(test.parallel, test.bearer, started, token.URL))
			t.Cleanup(denied.Close)
			healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set(distribution.HeaderDockerContentDigest, wantDigest)
				writeString(t, w, body)
			}))
			t.Cleanup(healthy.Close)

			cfg := upstream.Config{Registry: healthy.URL, Mirrors: []string{denied.URL}, MirrorForbiddenPolicy: "public"}
			if test.parallel {
				pending := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
					close(started)
					<-r.Context().Done()
					close(canceled)
				}))
				t.Cleanup(pending.Close)
				cfg.Mirrors = append(cfg.Mirrors, pending.URL)
				cfg.Blob.MaxConcurrentAttempts = 2
			}
			client := newTestClient(map[string]upstream.Config{"hub": cfg})
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			resp, err := client.GetBlob(ctx, upstream.GetBlobRequest{
				UpstreamAlias: "hub", Repo: "library/test", Digest: wantDigest, Method: http.MethodGet,
			})
			requireNoError(t, err, "get blob")
			got, err := io.ReadAll(resp.Body)
			closeBody(t, resp.Body)
			requireNoError(t, err, "read selected blob")
			requireEqual(t, string(got), body, "selected blob")
			if !test.parallel {
				return
			}
			select {
			case <-canceled:
			case <-ctx.Done():
				t.Fatal("winning candidate did not cancel the pending mirror")
			}
		})
	}
}

func unauthorizedBlobMirrorHandler(parallel, bearer bool, started <-chan struct{}, tokenURL string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if parallel {
			select {
			case <-started:
			case <-r.Context().Done():
				return
			}
		}
		if bearer && r.Header.Get("Authorization") == "" {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="%s/token"`, tokenURL))
		}
		w.WriteHeader(http.StatusUnauthorized)
	}
}
