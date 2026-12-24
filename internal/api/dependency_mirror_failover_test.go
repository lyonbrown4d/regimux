package api_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	collectionlist "github.com/arcgolabs/collectionx/list"
	"github.com/arcgolabs/httpx"
	"github.com/lyonbrown4d/regimux/internal/api"
	"github.com/lyonbrown4d/regimux/internal/config"
	"github.com/lyonbrown4d/regimux/internal/ecosystems/dist"
	"github.com/lyonbrown4d/regimux/internal/ecosystems/golang"
	"github.com/lyonbrown4d/regimux/internal/ecosystems/maven"
	"github.com/lyonbrown4d/regimux/internal/ecosystems/npm"
	"github.com/lyonbrown4d/regimux/internal/ecosystems/pypi"
	"github.com/lyonbrown4d/regimux/internal/store/meta"
	"github.com/lyonbrown4d/regimux/internal/store/object"
	"github.com/stretchr/testify/require"
)

func TestDependencyMirrorsContinueAfterAnonymousUnauthorized(t *testing.T) {
	var denied, served atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(origin.Close)
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		denied.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(first.Close)
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.Add(1)
		var mediaType, body string
		switch {
		case strings.HasSuffix(r.URL.Path, ".info"):
			mediaType, body = "application/json", `{"Version":"v1.0.0","Time":"2026-12-24T00:00:00Z"}`
		case strings.HasSuffix(r.URL.Path, ".pom"):
			mediaType, body = "application/xml", "<project/>"
		case strings.HasSuffix(r.URL.Path, ".tar.xz"):
			mediaType, body = "application/octet-stream", "dist content"
		case strings.Contains(r.URL.Path, "/simple/"):
			mediaType, body = "text/html", "<html><body>demo package</body></html>"
		default:
			mediaType, body = "application/json", `{"name":"demo","versions":{}}`
		}
		w.Header().Set("Content-Type", mediaType)
		_, err := io.WriteString(w, body)
		if err != nil {
			t.Errorf("write fixture response: %v", err)
		}
	}))
	t.Cleanup(second.Close)

	for _, authenticated := range []bool{false, true} {
		name := "anonymous"
		upstream := config.DependencyUpstreamConfig{Registry: origin.URL, Mirrors: []string{first.URL, second.URL}}
		if authenticated {
			name = "configured_credentials"
			upstream.Auth = config.AuthConfig{Type: "bearer", Token: "test-token"}
		}
		t.Run(name, func(t *testing.T) {
			base := startDependencyMirrorAPI(t, upstream)
			client := &http.Client{Timeout: 15 * time.Second}
			t.Cleanup(client.CloseIdleConnections)
			for _, path := range []string{
				"/go/default/example.test/demo/@v/v1.0.0.info",
				"/npm/default/demo",
				"/pypi/default/simple/demo/",
				"/maven/central/example/demo/1/demo-1.pom",
				"/dist/nodejs/v1/demo.tar.xz",
			} {
				t.Run(path, func(t *testing.T) {
					deniedBefore, servedBefore := denied.Load(), served.Load()
					resp, err := httpGetWithClient(client, base+path)
					require.NoError(t, err)
					body := readHTTPResponse(t, resp)
					require.Equal(t, deniedBefore+1, denied.Load(), "denied mirror requests")
					if authenticated {
						require.Equal(t, http.StatusUnauthorized, resp.StatusCode, "%s", body)
						require.Equal(t, servedBefore, served.Load(), "last mirror must not be contacted")
						return
					}
					require.Equal(t, http.StatusOK, resp.StatusCode, "%s", body)
					require.Equal(t, servedBefore+1, served.Load(), "last mirror requests")
				})
			}
		})
	}
}

func startDependencyMirrorAPI(t *testing.T, upstream config.DependencyUpstreamConfig) string {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Go = config.DependencyEcosystemConfig{"default": upstream}
	cfg.NPM = config.DependencyEcosystemConfig{"default": upstream}
	cfg.PyPI = config.DependencyEcosystemConfig{"default": upstream}
	cfg.Maven = config.DependencyEcosystemConfig{"central": upstream}
	cfg.Dist = config.DistEcosystemConfig{"nodejs": {Registry: upstream.Registry, Mirrors: upstream.Mirrors, Auth: upstream.Auth}}

	metadata, err := meta.OpenSQLiteWithOptions(t.Context(), meta.DBOptions{Path: filepath.Join(t.TempDir(), "regimux.db")})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, metadata.Close()) })
	objects, err := object.NewLocal(t.TempDir())
	require.NoError(t, err)
	logger := slog.New(slog.DiscardHandler)
	return startAPIServerWithOptions(t, api.Options{
		Logger: logger, Middleware: cfg.Server.Middleware,
		Endpoints: collectionlist.NewList[httpx.Endpoint](
			golang.NewEndpoint(golang.NewService(golang.ServiceDependencies{Config: cfg, Metadata: metadata, Objects: objects, Logger: logger})),
			npm.NewEndpoint(npm.NewService(npm.ServiceDependencies{Config: cfg, Metadata: metadata, Objects: objects, Logger: logger})),
			pypi.NewEndpoint(pypi.NewService(pypi.ServiceDependencies{Config: cfg, Metadata: metadata, Objects: objects, Logger: logger})),
			maven.NewEndpoint(maven.NewService(maven.ServiceDependencies{Config: cfg, Metadata: metadata, Objects: objects, Logger: logger})),
			dist.NewEndpoint(dist.NewService(dist.ServiceDependencies{Config: cfg, Metadata: metadata, Objects: objects, Logger: logger})),
		),
	})
}
