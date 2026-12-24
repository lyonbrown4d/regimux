package upstream_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	collectionmapping "github.com/arcgolabs/collectionx/mapping"
	"github.com/lyonbrown4d/regimux/internal/ecosystems/container/upstream"
	"github.com/lyonbrown4d/regimux/pkg/distribution"
)

func TestClientGetManifestRetriesTransientTransportError(t *testing.T) {
	t.Parallel()

	var requests atomic.Int32
	registryServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Helper()
		request := requests.Add(1)
		requireEqual(t, r.URL.Path, "/v2/library/nginx/manifests/latest", "manifest path")
		if request == 1 {
			<-r.Context().Done()
			return
		}
		body := `{"schemaVersion":2}`
		w.Header().Set(distribution.HeaderDockerContentDigest, "sha256:abc")
		w.Header().Set(distribution.HeaderContentType, distribution.MediaTypeDockerManifest)
		w.Header().Set(distribution.HeaderContentLength, strconv.Itoa(len(body)))
		writeString(t, w, body)
	}))
	defer registryServer.Close()

	client := newTestClient(map[string]upstream.Config{
		"hub": {
			Registry: registryServer.URL,
			HTTP: upstream.HTTPConfig{
				Timeout: 100 * time.Millisecond,
				Retry: upstream.HTTPRetryConfig{
					Enabled:    true,
					MaxRetries: 1,
					WaitMin:    time.Millisecond,
					WaitMax:    time.Millisecond,
				},
			},
		},
	})

	resp, err := client.GetManifest(context.Background(), upstream.GetManifestRequest{
		UpstreamAlias: "hub",
		Repo:          "library/nginx",
		Reference:     "latest",
	})
	requireNoError(t, err, "GetManifest")
	closeBody(t, resp.Body)
	requireEqual(t, requests.Load(), int32(2), "registry requests")
}

func TestClientGetManifestKeepsFinalRetryStatus(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		finalStatus int
		replyStatus int
	}{
		{http.StatusTooManyRequests, http.StatusTooManyRequests},
		{http.StatusServiceUnavailable, http.StatusBadGateway},
	} {
		t.Run(http.StatusText(tc.finalStatus), func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if requests.Add(1) == 1 {
					w.WriteHeader(http.StatusBadGateway)
					return
				}
				w.WriteHeader(tc.finalStatus)
			}))
			defer server.Close()

			client := newTestClient(map[string]upstream.Config{
				"hub": {
					Registry: server.URL,
					HTTP: upstream.HTTPConfig{
						Retry: upstream.HTTPRetryConfig{
							Enabled:    true,
							MaxRetries: 1,
							WaitMin:    time.Millisecond,
						},
					},
				},
			})
			_, err := client.GetManifest(t.Context(), upstream.GetManifestRequest{
				UpstreamAlias: "hub",
				Repo:          "library/nginx",
				Reference:     "latest",
			})
			requireErrorStatus(t, err, tc.replyStatus)
			requireEqual(t, requests.Load(), int32(2), "registry requests")
		})
	}
}

func TestClientGetManifestCancelsDuringRetryBackoff(t *testing.T) {
	t.Parallel()

	var requests atomic.Int32
	server := httptest.NewServer(statusHandler(http.StatusServiceUnavailable, &requests))
	defer server.Close()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	logger := slog.New(slog.NewTextHandler(retryLogWriter(func(data []byte) (int, error) {
		if bytes.Contains(data, []byte("retrying upstream request")) {
			cancel()
		}
		return len(data), nil
	}), nil))
	configs := collectionmapping.NewOrderedMap[string, upstream.Config]()
	configs.Set("hub", upstream.Config{
		Registry: server.URL,
		HTTP: upstream.HTTPConfig{Retry: upstream.HTTPRetryConfig{
			Enabled:    true,
			MaxRetries: 1,
			WaitMin:    time.Second,
		}},
	})
	client := upstream.NewClientFromConfigs(configs, logger, nil, nil)

	_, err := client.GetManifest(ctx, upstream.GetManifestRequest{
		UpstreamAlias: "hub",
		Repo:          "library/nginx",
		Reference:     "latest",
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("GetManifest() error = %v, want context.Canceled", err)
	}
	requireEqual(t, requests.Load(), int32(1), "registry requests")
}

type retryLogWriter func([]byte) (int, error)

func (w retryLogWriter) Write(data []byte) (int, error) {
	return w(data)
}
