package golang_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/arcgolabs/httpx"
	stdadapter "github.com/arcgolabs/httpx/adapter/std"
	"github.com/lyonbrown4d/regimux/internal/ecosystems/golang"
)

func TestHTTPUnsupportedSumDBProbe(t *testing.T) {
	for _, test := range []struct {
		name     string
		endpoint httpx.Endpoint
		path     string
	}{
		{"aliased", golang.NewEndpoint(nil), "/go/default/sumdb/sum.golang.org/supported"},
		{"root", golang.NewRootEndpoint(nil), "/sumdb/sum.golang.org/supported"},
		{"custom database", golang.NewEndpoint(nil), "/go/default/sumdb/checksums.example.com/supported"},
	} {
		t.Run(test.name, func(t *testing.T) {
			adapter := stdadapter.New(nil)
			server := httpx.New(httpx.WithAdapter(adapter))
			server.RegisterOnly(test.endpoint)

			for _, method := range []string{http.MethodGet, http.MethodHead} {
				req := httptest.NewRequestWithContext(t.Context(), method, test.path, nil)
				resp := httptest.NewRecorder()
				adapter.Router().ServeHTTP(resp, req)
				if resp.Code != http.StatusNotFound {
					t.Errorf("%s %s returned %d, want 404", method, test.path, resp.Code)
				}
			}
		})
	}
}
