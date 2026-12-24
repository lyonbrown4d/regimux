package npm_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/lyonbrown4d/regimux/internal/config"
	"github.com/lyonbrown4d/regimux/internal/ecosystem"
	"github.com/lyonbrown4d/regimux/internal/ecosystems/npm"
	"github.com/lyonbrown4d/regimux/internal/store/meta"
	"github.com/lyonbrown4d/regimux/internal/store/object"
)

type gatedWarmPullStore struct {
	*meta.SQLStore
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (s *gatedWarmPullStore) RecordClientPullBatch(ctx context.Context, key meta.PullKey, batch meta.ClientPullBatch) error {
	s.once.Do(func() { close(s.started) })
	select {
	case <-s.release:
		if err := s.SQLStore.RecordClientPullBatch(ctx, key, batch); err != nil {
			return fmt.Errorf("record test pull batch: %w", err)
		}
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait for test batch: %w", ctx.Err())
	}
}

func TestWarmResponsesDoNotWaitForPullCountsAndCloseDrainsThem(t *testing.T) {
	service, store := newGatedWarmPullService(t)
	getMetadata := func(want string) {
		t.Helper()
		response, err := service.Get(t.Context(), npm.Request{Alias: "npmjs", Tail: "demo"})
		requireNoError(t, "get npm metadata", err)
		if response.Cache != want {
			t.Fatalf("cache = %q, want %q", response.Cache, want)
		}
		readJSON(t, response)
	}

	getMetadata("miss")
	getMetadata("hit")
	select {
	case <-store.started:
	case <-time.After(2 * time.Second):
		t.Fatal("background pull did not start")
	}

	// All of these requests can finish even though the writer is still blocked.
	for range 8 {
		getMetadata("hit")
	}
	close(store.release)
	requireNoError(t, "drain pulls", service.Close(t.Context()))
	key := meta.PullKey{
		Alias: ecosystem.ScopedAlias(ecosystem.NPM, "npmjs"), Repository: "demo", Reference: "metadata",
	}
	record, ok, err := store.Pull(t.Context(), key)
	requireNoError(t, "read pull count", err)
	if !ok || record.Count != 10 {
		t.Fatalf("pull record = %+v, want 10 total pulls", record)
	}
	getMetadata("hit")
	record, ok, err = store.Pull(t.Context(), key)
	requireNoError(t, "read synchronous pull count after close", err)
	if !ok || record.Count != 11 {
		t.Fatalf("pull record after close = %+v, want 11 total pulls", record)
	}
}

func newGatedWarmPullService(t *testing.T) (*npm.Service, *gatedWarmPullStore) {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		writeResponse(t, w, `{"versions":{}}`)
	}))
	t.Cleanup(upstream.Close)
	db, err := meta.OpenSQLiteWithOptions(t.Context(), meta.DBOptions{Path: filepath.Join(t.TempDir(), "npm.db")})
	requireNoError(t, "open metadata", err)
	t.Cleanup(func() { requireNoError(t, "close metadata", db.Close()) })
	store := &gatedWarmPullStore{SQLStore: db, started: make(chan struct{}), release: make(chan struct{})}
	objects, err := object.NewLocal(t.TempDir())
	requireNoError(t, "open objects", err)
	service := npm.NewService(npm.ServiceDependencies{
		Config:   config.Config{NPM: config.DependencyEcosystemConfig{"npmjs": {Registry: upstream.URL}}},
		Metadata: store, Objects: objects,
	})
	startCtx, cancelStart := context.WithCancel(t.Context())
	defer cancelStart()
	requireNoError(t, "start npm warm history", service.Start(startCtx))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		requireNoError(t, "close npm pull history", service.Close(ctx))
	})
	return service, store
}
