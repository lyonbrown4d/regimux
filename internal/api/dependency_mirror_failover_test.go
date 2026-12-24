package api_test

import (
	"fmt"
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

var dependencyMirrorTestPaths = [...]string{
	"/go/default/example.test/demo/@v/v1.0.0.info",
	"/npm/default/demo",
	"/pypi/default/simple/demo/",
	"/maven/central/example/demo/1/demo-1.pom",
	"/dist/nodejs/v1/demo.tar.xz",
}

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
	second := httptest.NewServer(dependencyArtifactHandler(t, &served))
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
			wantStatus, wantServed := http.StatusOK, int32(1)
			if authenticated {
				wantStatus, wantServed = http.StatusUnauthorized, 0
			}
			for _, path := range dependencyMirrorTestPaths {
				t.Run(path, func(t *testing.T) {
					deniedBefore, servedBefore := denied.Load(), served.Load()
					resp, err := httpGetWithClient(client, base+path)
					require.NoError(t, err)
					body := readHTTPResponse(t, resp)
					require.Equal(t, int32(1), denied.Load()-deniedBefore, "denied mirror requests")
					require.Equal(t, wantStatus, resp.StatusCode, "%s", body)
					require.Equal(t, wantServed, served.Load()-servedBefore, "last mirror requests")
				})
			}
		})
	}
}

func dependencyArtifactHandler(t *testing.T, served *atomic.Int32) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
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
	}
}

func TestDependencyMirrorUnauthorizedWithTruncatedBody(t *testing.T) {
	client := &http.Client{Timeout: 15 * time.Second}
	t.Cleanup(client.CloseIdleConnections)
	denied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusUnauthorized)
		_, err := io.WriteString(w, "incomplete")
		if err != nil {
			t.Errorf("write fixture response: %v", err)
		}
	}))
	t.Cleanup(denied.Close)
	unavailable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(unavailable.Close)
	var backupRequests atomic.Int32
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		backupRequests.Add(1)
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(backup.Close)

	for _, tc := range []struct {
		name       string
		config     config.DependencyUpstreamConfig
		wantStatus int
		wantBackup int32
	}{
		{"primary", config.DependencyUpstreamConfig{Registry: denied.URL, Mirrors: []string{backup.URL}}, http.StatusUnauthorized, 0},
		{"authenticated mirror", config.DependencyUpstreamConfig{
			Registry: unavailable.URL, Mirrors: []string{denied.URL, backup.URL},
			Auth: config.AuthConfig{Type: "bearer", Token: "test-token"},
		}, http.StatusUnauthorized, 0},
		{"anonymous mirror", config.DependencyUpstreamConfig{
			Registry: unavailable.URL, Mirrors: []string{denied.URL, backup.URL},
		}, http.StatusTeapot, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := startDependencyMirrorAPI(t, tc.config)
			for _, path := range dependencyMirrorTestPaths {
				t.Run(path, func(t *testing.T) {
					before := backupRequests.Load()
					resp, err := httpGetWithClient(client, base+path)
					require.NoError(t, err)
					body := readHTTPResponse(t, resp)
					require.Equal(t, tc.wantStatus, resp.StatusCode, "%s", body)
					require.Empty(t, body)
					require.Equal(t, tc.wantBackup, backupRequests.Load()-before, "backup mirror requests")
				})
			}
		})
	}
}

func TestGoMirrorPreservesPrimaryMissAfterFallback(t *testing.T) {
	client := &http.Client{Timeout: 15 * time.Second}
	t.Cleanup(client.CloseIdleConnections)
	const primaryBody = "module not found at the primary"
	const mirrorBody = `{"Version":"v1.0.0","Time":"2026-12-24T00:00:00Z"}`
	for _, tc := range []struct {
		primaryStatus int
		mirrorStatus  int
		wantStatus    int
		wantBody      string
	}{
		{http.StatusNotFound, http.StatusServiceUnavailable, http.StatusNotFound, primaryBody},
		{http.StatusGone, http.StatusServiceUnavailable, http.StatusGone, primaryBody},
		{http.StatusNotFound, http.StatusUnauthorized, http.StatusNotFound, primaryBody},
		{http.StatusGone, 0, http.StatusGone, primaryBody},
		{http.StatusNotFound, http.StatusOK, http.StatusOK, mirrorBody},
		{http.StatusNotFound, http.StatusForbidden, http.StatusForbidden, mirrorBody},
	} {
		t.Run(fmt.Sprintf("primary_%d/mirror_%d", tc.primaryStatus, tc.mirrorStatus), func(t *testing.T) {
			primary, _ := startGoModuleFixture(t, tc.primaryStatus, primaryBody)
			mirror, mirrorRequests := startGoModuleFixture(t, tc.mirrorStatus, mirrorBody)
			base := startDependencyMirrorAPI(t, config.DependencyUpstreamConfig{Registry: primary, Mirrors: []string{mirror}})
			resp, err := httpGetWithClient(client, base+"/go/default/example.test/demo/@v/v1.0.0.info")
			require.NoError(t, err)
			body := readHTTPResponse(t, resp)
			require.Positive(t, mirrorRequests.Load())
			require.Equal(t, tc.wantStatus, resp.StatusCode, "%s", body)
			require.Equal(t, tc.wantBody, string(body))
		})
	}
}

func startGoModuleFixture(t *testing.T, status int, body string) (string, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		if status == 0 {
			panic(http.ErrAbortHandler)
		}
		if status == http.StatusOK {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(status)
		if _, err := io.WriteString(w, body); err != nil {
			t.Errorf("write Go module fixture response: %v", err)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL, &requests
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
