package api_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	collectionlist "github.com/arcgolabs/collectionx/list"
	collectionmapping "github.com/arcgolabs/collectionx/mapping"
	"github.com/arcgolabs/httpx"
	"github.com/gofiber/fiber/v3"
	"github.com/lyonbrown4d/regimux/internal/api"
	"github.com/lyonbrown4d/regimux/internal/cache/backend"
	"github.com/lyonbrown4d/regimux/internal/config"
	"github.com/lyonbrown4d/regimux/internal/ecosystems/container"
	"github.com/lyonbrown4d/regimux/internal/ecosystems/container/cache"
	"github.com/lyonbrown4d/regimux/internal/ecosystems/container/upstream"
	"github.com/lyonbrown4d/regimux/internal/ecosystems/golang"
	"github.com/lyonbrown4d/regimux/internal/store/meta"
	"github.com/lyonbrown4d/regimux/internal/store/object"
	"github.com/lyonbrown4d/regimux/internal/testkit"
	"github.com/opencontainers/go-digest"
	"github.com/opencontainers/image-spec/specs-go"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/samber/oops"
	"github.com/stretchr/testify/require"
)

const (
	parallelPullTimeout = 10 * time.Second
	pullsPerObject      = 4
)

func TestParallelColdAndWarmArtifactAndImagePulls(t *testing.T) {
	manifest, imageConfig, layer := parallelPullImage(t)
	initial := []*parallelPullObject{
		parallelPullModule(t, "v1.0.0"),
		parallelPullModule(t, "v1.0.1"),
		manifest,
	}
	blobs := []*parallelPullObject{imageConfig, layer}
	objects := append(initial, blobs...)
	releaseInitial := holdParallelPullObjects(initial)
	defer releaseInitial()
	releaseBlobs := holdParallelPullObjects(blobs)
	defer releaseBlobs()
	baseURL := startParallelPullAPI(t, startParallelPullOrigin(t, objects), objects)
	client := &http.Client{Timeout: 2 * parallelPullTimeout}
	t.Cleanup(client.CloseIdleConnections)
	if !t.Run("cold", func(t *testing.T) {
		checkParallelPullWave(t, client, baseURL, initial, releaseInitial)
		checkParallelPullWave(t, client, baseURL, blobs, releaseBlobs)
		checkParallelPullOriginCounts(t, objects)
	}) {
		return
	}
	t.Run("warm", func(t *testing.T) {
		checkParallelPullWave(t, client, baseURL, initial, nil)
		checkParallelPullWave(t, client, baseURL, blobs, nil)
		checkParallelPullOriginCounts(t, objects)
	})
}

type parallelPullObject struct {
	path, originPath, mediaType string
	body                        []byte
	digest                      digest.Digest
	accepted                    chan struct{}
	arrived                     chan struct{}
	release                     <-chan struct{}
	requests                    atomic.Int32
}

func holdParallelPullObjects(objects []*parallelPullObject) func() {
	release := make(chan struct{})
	for _, obj := range objects {
		obj.accepted = make(chan struct{}, pullsPerObject)
		obj.arrived = make(chan struct{})
		obj.release = release
	}
	return sync.OnceFunc(func() { close(release) })
}

func startParallelPullOrigin(t *testing.T, objects []*parallelPullObject) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected origin request: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	})
	for _, obj := range objects {
		mux.HandleFunc("GET "+obj.originPath, obj.serve(t))
	}
	origin := httptest.NewServer(mux)
	t.Cleanup(origin.Close)
	return origin.URL
}

func (obj *parallelPullObject) serve(t *testing.T) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if obj.requests.Add(1) == 1 {
			close(obj.arrived)
		}
		select {
		case <-obj.release:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", obj.mediaType)
		w.Header().Set("Content-Length", strconv.Itoa(len(obj.body)))
		if obj.digest != "" {
			w.Header().Set("Docker-Content-Digest", obj.digest.String())
		}
		if _, err := w.Write(obj.body); err != nil {
			t.Errorf("write origin response for %s: %v", obj.originPath, err)
		}
	}
}

func startParallelPullAPI(t *testing.T, origin string, fixtures []*parallelPullObject) string {
	t.Helper()
	metadata, err := meta.OpenSQLiteWithOptions(t.Context(), meta.DBOptions{Path: filepath.Join(t.TempDir(), "regimux.db")})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, metadata.Close()) })
	objects, err := object.NewLocal(t.TempDir())
	require.NoError(t, err)
	logger := slog.New(slog.DiscardHandler)
	goService := golang.NewService(golang.ServiceDependencies{
		Config:   config.Config{Go: config.DependencyEcosystemConfig{"default": {Registry: origin + "/go"}}},
		Metadata: metadata, Objects: objects, Logger: logger,
	})
	registries := collectionmapping.NewOrderedMap[string, upstream.Config]()
	registries.Set("hub", upstream.Config{Registry: origin + "/oci", Auth: upstream.AuthConfig{Type: "anonymous"}})
	cacheBackend := backend.NewMemory(backend.MemoryOptions{})
	t.Cleanup(func() { require.NoError(t, cacheBackend.Close()) })
	proxy := cache.NewProxy(cache.ProxyDependencies{
		Client: upstream.NewClient(upstream.ClientDependencies{Configs: registries, Logger: logger}),
		// Use stored blob fills to avoid the streamed follower fallback timer.
		Cache: cacheBackend, Metadata: metadata, Objects: objects, Logger: logger,
	})
	return startAPIServerWithOptions(t, api.Options{
		Logger:      logger,
		Middleware:  config.DefaultConfig().Server.Middleware,
		FiberRoutes: collectionlist.NewList[api.FiberRoute](parallelPullIngress(fixtures)),
		Endpoints: collectionlist.NewList[httpx.Endpoint](
			golang.NewEndpoint(goService),
			container.NewRegistryEndpoint(proxy.Manifests(), proxy.Blobs(), proxy.Tags(), proxy.Referrers(), logger),
		),
	})
}

type parallelPullIngress []*parallelPullObject

func (fixtures parallelPullIngress) RegisterFiber(app *fiber.App) {
	app.Use(func(c fiber.Ctx) error {
		for _, obj := range fixtures {
			if obj.path == c.Path() {
				select {
				case obj.accepted <- struct{}{}:
				default:
				}
			}
		}
		return oops.Wrapf(c.Next(), "serve pull for %s", c.Path())
	})
}

func checkParallelPullWave(t *testing.T, client *http.Client, baseURL string, objects []*parallelPullObject, release func()) {
	t.Helper()
	ctx := t.Context()
	var next atomic.Int32
	run := testkit.StartConcurrent(pullsPerObject*len(objects), func() (struct{}, error) {
		obj := objects[int(next.Add(1)-1)%len(objects)]
		return struct{}{}, checkParallelPull(ctx, client, baseURL, obj)
	}).WithTimeout(2 * parallelPullTimeout)
	if release != nil {
		defer release()
		waitForParallelPullOrigins(t, objects)
		release()
	}
	run.Wait(t)
}

func waitForParallelPullOrigins(t *testing.T, objects []*parallelPullObject) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), parallelPullTimeout)
	defer cancel()
	// Wait for every caller to enter the API and every distinct cold key to
	// reach the origin. Serialized fills cannot make progress past this gate.
	for _, obj := range objects {
		for i := range pullsPerObject {
			select {
			case <-obj.accepted:
			case <-ctx.Done():
				t.Fatalf("only %d/%d callers for %s reached the API", i, pullsPerObject, obj.path)
			}
		}
		select {
		case <-obj.arrived:
		case <-ctx.Done():
			t.Fatalf("cold fill for %s did not reach origin while other fills were held", obj.path)
		}
	}
}

func checkParallelPull(ctx context.Context, client *http.Client, baseURL string, obj *parallelPullObject) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+obj.path, http.NoBody)
	if err != nil {
		return fmt.Errorf("create request for %s: %w", obj.path, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("GET %s: %w", obj.path, err)
	}
	body, readErr := io.ReadAll(resp.Body)
	if err := errors.Join(readErr, resp.Body.Close()); err != nil {
		return fmt.Errorf("read response for %s: %w", obj.path, err)
	}
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, obj.body) {
		return fmt.Errorf("GET %s: status %d, response SHA-256 %s, want 200 and %s", obj.path, resp.StatusCode, digest.FromBytes(body), digest.FromBytes(obj.body))
	}
	if got := resp.Header.Get("Docker-Content-Digest"); obj.digest != "" && got != obj.digest.String() {
		return fmt.Errorf("GET %s: digest header %q, want %s", obj.path, got, obj.digest)
	}
	return nil
}

func checkParallelPullOriginCounts(t *testing.T, objects []*parallelPullObject) {
	t.Helper()
	for _, obj := range objects {
		if got := obj.requests.Load(); got != 1 {
			t.Errorf("origin GET %s count = %d, want 1 total", obj.originPath, got)
		}
	}
}

func parallelPullModule(t *testing.T, version string) *parallelPullObject {
	t.Helper()
	const module = "example.test/pull"
	var body bytes.Buffer
	archive := zip.NewWriter(&body)
	entry, err := archive.Create(module + "@" + version + "/go.mod")
	require.NoError(t, err)
	_, err = io.WriteString(entry, "module "+module+"\n\ngo 1.24\n\n// "+version+"\n")
	require.NoError(t, err)
	require.NoError(t, archive.Close())
	tail := "/" + module + "/@v/" + version + ".zip"
	return &parallelPullObject{path: "/go/default" + tail, originPath: "/go" + tail, mediaType: "application/zip", body: body.Bytes()}
}

func parallelPullImage(t *testing.T) (manifest, imageConfig, layer *parallelPullObject) {
	t.Helper()
	var tarBody bytes.Buffer
	archive := tar.NewWriter(&tarBody)
	const payload = "regimux OCI fixture\n"
	require.NoError(t, archive.WriteHeader(&tar.Header{Name: "payload.txt", Mode: 0o644, Size: int64(len(payload))}))
	_, err := io.WriteString(archive, payload)
	require.NoError(t, err)
	require.NoError(t, archive.Close())
	layer = parallelPullOCIObject("", ocispec.MediaTypeImageLayer, tarBody.Bytes())
	configBody, err := json.Marshal(ocispec.Image{
		Platform: ocispec.Platform{Architecture: "amd64", OS: "linux"},
		RootFS:   ocispec.RootFS{Type: "layers", DiffIDs: []digest.Digest{layer.digest}},
	})
	require.NoError(t, err)
	imageConfig = parallelPullOCIObject("", ocispec.MediaTypeImageConfig, configBody)
	manifestBody, err := json.Marshal(ocispec.Manifest{
		Versioned: specs.Versioned{SchemaVersion: 2}, MediaType: ocispec.MediaTypeImageManifest,
		Config: ocispec.Descriptor{Digest: imageConfig.digest, Size: int64(len(configBody)), MediaType: imageConfig.mediaType},
		Layers: []ocispec.Descriptor{{Digest: layer.digest, Size: int64(len(layer.body)), MediaType: layer.mediaType}},
	})
	require.NoError(t, err)
	return parallelPullOCIObject("/manifests/latest", ocispec.MediaTypeImageManifest, manifestBody), imageConfig, layer
}

func parallelPullOCIObject(suffix, mediaType string, body []byte) *parallelPullObject {
	bodyDigest := digest.FromBytes(body)
	if suffix == "" {
		suffix = "/blobs/" + bodyDigest.String()
	}
	return &parallelPullObject{
		path: "/v2/hub/library/parallel-pull" + suffix, originPath: "/oci/v2/library/parallel-pull" + suffix,
		mediaType: mediaType, body: body, digest: bodyDigest,
	}
}
