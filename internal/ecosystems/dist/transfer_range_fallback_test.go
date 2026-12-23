package dist_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/lyonbrown4d/regimux/internal/config"
	"github.com/lyonbrown4d/regimux/internal/ecosystems/dist"
)

func TestDistRangeFallsBackWithoutReadingRetryableErrorBody(t *testing.T) {
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusServiceUnavailable)
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("flush primary status: %v", err)
			return
		}
		<-r.Context().Done()
	}))
	t.Cleanup(primary.Close)
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Range"); got != "bytes=2-4" {
			t.Errorf("upstream Range=%q", got)
		}
		w.Header().Set("Content-Range", "bytes 2-4/22")
		w.Header().Set("Content-Length", "3")
		w.WriteHeader(http.StatusPartialContent)
		if _, err := w.Write([]byte(testZIPBody[2:5])); err != nil {
			t.Errorf("write range: %v", err)
		}
	}))
	t.Cleanup(mirror.Close)
	service := dist.NewService(dist.ServiceDependencies{
		Config: config.Config{Dist: config.DistEcosystemConfig{"gradle": {
			Registry: primary.URL, Mirrors: []string{mirror.URL},
		}}},
	})
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	response, err := service.Get(ctx, dist.Request{Alias: "gradle", Tail: "gradle-8.7-bin.zip", Method: http.MethodGet, Range: "bytes=2-4"})
	requireNoError(t, "get range via mirror", err)
	body := readResponse(t, response)
	if response.Status != http.StatusPartialContent || body != testZIPBody[2:5] || response.Headers.Get("Content-Range") != "bytes 2-4/22" {
		t.Fatalf("status=%d body=%q Content-Range=%q", response.Status, body, response.Headers.Get("Content-Range"))
	}
}
