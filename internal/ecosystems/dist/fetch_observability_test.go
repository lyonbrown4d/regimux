package dist_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/lyonbrown4d/regimux/internal/config"
	"github.com/lyonbrown4d/regimux/internal/ecosystems/dist"
	"github.com/lyonbrown4d/regimux/internal/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	distPrimaryHost = "primary.example:8443"
	distMirrorHost  = "mirror.example"
	distTestTail    = "gradle-8.7-bin.zip"
)

type distAttemptStep struct {
	status     int
	requestErr error
	bodyErr    error
	wait       bool
	reason     string
	level      string
}

func TestDistFetchCandidateObservability(t *testing.T) {
	ok := distAttemptStep{status: http.StatusOK, level: "DEBUG"}
	statusFailure := distAttemptStep{status: http.StatusServiceUnavailable, reason: "http_status_503", level: "WARN"}
	missing := distAttemptStep{status: http.StatusNotFound, reason: "http_status_404", level: "DEBUG"}
	requestFailure := distAttemptStep{
		requestErr: errors.New("dial failed with transport-secret"), reason: "network", level: "WARN",
	}
	tests := []struct {
		name           string
		steps          []distAttemptStep
		withMirror     bool
		responseStatus int
	}{
		{name: "success reports upstream 200 for local 206", steps: []distAttemptStep{ok}, responseStatus: http.StatusPartialContent},
		{name: "retryable status skips body and advances", steps: []distAttemptStep{
			{status: http.StatusServiceUnavailable, bodyErr: errors.New("fallback body should not be read"), reason: "http_status_503", level: "WARN"}, ok,
		}, withMirror: true, responseStatus: http.StatusPartialContent},
		{name: "request error advances", steps: []distAttemptStep{requestFailure, ok}, withMirror: true, responseStatus: http.StatusPartialContent},
		{name: "body error retains upstream status and advances", steps: []distAttemptStep{
			{status: http.StatusOK, bodyErr: errors.New("body-secret"), reason: "transfer_failed", level: "WARN"}, ok,
		}, withMirror: true, responseStatus: http.StatusPartialContent},
		{name: "header timeout advances", steps: []distAttemptStep{
			{wait: true, reason: "timeout", level: "WARN"}, ok,
		}, withMirror: true, responseStatus: http.StatusPartialContent},
		{name: "exhausted candidates log the final request error", steps: []distAttemptStep{requestFailure, requestFailure}, withMirror: true},
		{name: "terminal retryable status is returned and warned", steps: []distAttemptStep{statusFailure}, responseStatus: http.StatusServiceUnavailable},
		{name: "terminal missing artifact stays debug", steps: []distAttemptStep{missing}, responseStatus: http.StatusNotFound},
		{name: "missing artifact that advances is warned", steps: []distAttemptStep{
			{status: http.StatusNotFound, reason: "http_status_404", level: "WARN"}, ok,
		}, withMirror: true, responseStatus: http.StatusPartialContent},
		{name: "forbidden stops even with a mirror", steps: []distAttemptStep{
			{status: http.StatusForbidden, reason: "http_status_403", level: "WARN"},
		}, withMirror: true, responseStatus: http.StatusForbidden},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			capture := newDistAttemptCapture(t)
			upstream := config.DistUpstreamConfig{
				Registry: "https://secret-user:secret-password@" + distPrimaryHost + "/endpoint-secret",
				Auth:     config.AuthConfig{Type: "bearer", Token: "auth-secret"},
			}
			if test.steps[0].wait {
				upstream.HTTP.AttemptTimeout = time.Second
			}
			if test.withMirror {
				upstream.Mirrors = []string{"https://" + distMirrorHost}
			}
			service := dist.NewService(dist.ServiceDependencies{
				Config: config.Config{Dist: config.DistEcosystemConfig{"gradle": upstream}},
				Client: distAttemptClient(t, test.steps), Logger: capture.logger, Events: capture.bus,
			})
			response, err := service.Get(t.Context(), dist.Request{
				Alias: "gradle", Tail: distTestTail + "?token=query-secret#fragment-secret", Range: "bytes=0-2",
			})
			checkDistAttemptResponse(t, response, err, test.responseStatus)
			capture.check(t, test.steps, test.withMirror)
		})
	}
}

func checkDistAttemptResponse(t *testing.T, response *dist.Response, err error, status int) {
	t.Helper()
	if status == 0 {
		require.Error(t, err, "exhausted candidates must return an error")
		require.Nil(t, response)
		return
	}
	requireNoError(t, "fetch distribution", err)
	assert.Equal(t, status, response.Status)
	assert.Equal(t, "zip", readResponse(t, response))
}

func TestDistFetchIfRangeRetryCountsAsOneCandidate(t *testing.T) {
	capture := newDistAttemptCapture(t)
	requests := 0
	client := &http.Client{Transport: distRoundTripper(func(req *http.Request) (*http.Response, error) {
		requests++
		if requests == 1 {
			assert.Equal(t, `"old"`, req.Header.Get("If-Range"))
			assert.Equal(t, "bytes=0-1", req.Header.Get("Range"))
			return &http.Response{
				StatusCode: http.StatusPartialContent, Header: http.Header{"Etag": {`"new"`}},
				Body: io.NopCloser(iotest.ErrReader(errors.New("mismatched body should not be read"))),
			}, nil
		}
		assert.Empty(t, req.Header.Get("If-Range"), "same-candidate retry sent If-Range")
		assert.Empty(t, req.Header.Get("Range"), "same-candidate retry sent Range")
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("zip"))}, nil
	})}
	service := dist.NewService(dist.ServiceDependencies{
		Config: config.Config{Dist: config.DistEcosystemConfig{"gradle": {Registry: "https://" + distPrimaryHost}}},
		Client: client, Logger: capture.logger, Events: capture.bus,
	})
	response, err := service.Get(t.Context(), dist.Request{
		Alias: "gradle", Tail: distTestTail, Range: "bytes=0-1", IfRange: `"old"`,
	})
	requireNoError(t, "get full distribution after If-Range mismatch", err)
	body := readResponse(t, response)
	if requests != 2 || response.Status != http.StatusOK || body != "zip" {
		t.Fatalf("requests=%d status=%d body=%q, want two requests and full body", requests, response.Status, body)
	}
	capture.check(t, []distAttemptStep{{status: http.StatusOK, level: "DEBUG"}}, false)
}

type distRoundTripper func(*http.Request) (*http.Response, error)

func (f distRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func distAttemptClient(t *testing.T, steps []distAttemptStep) *http.Client {
	t.Helper()
	called := 0
	return &http.Client{Transport: distRoundTripper(func(req *http.Request) (*http.Response, error) {
		if called >= len(steps) {
			t.Errorf("unexpected upstream request to %s", req.URL.Host)
			return nil, errors.New("unexpected upstream request")
		}
		step := steps[called]
		wantHost := []string{distPrimaryHost, distMirrorHost}[called]
		called++
		assert.Equal(t, wantHost, req.URL.Host)
		assert.Equal(t, "Bearer auth-secret", req.Header.Get("Authorization"))
		assert.Equal(t, "query-secret", req.URL.Query().Get("token"))
		if step.wait {
			<-req.Context().Done()
			return nil, req.Context().Err()
		}
		if step.requestErr != nil {
			return nil, step.requestErr
		}
		body := io.NopCloser(strings.NewReader("zip"))
		if step.bodyErr != nil {
			body = io.NopCloser(iotest.ErrReader(step.bodyErr))
		}
		return &http.Response{StatusCode: step.status, Header: http.Header{}, Body: body}, nil
	})}
}

type distAttemptCapture struct {
	logger    *slog.Logger
	bus       events.Bus
	logs      bytes.Buffer
	requests  []events.UpstreamRequest
	failovers []events.UpstreamFailover
}

func newDistAttemptCapture(t *testing.T) *distAttemptCapture {
	t.Helper()
	capture := &distAttemptCapture{bus: events.NewBus(slog.New(slog.DiscardHandler))}
	capture.logger = slog.New(slog.NewJSONHandler(&capture.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	t.Cleanup(func() { requireNoError(t, "close event bus", capture.bus.Close()) })
	for _, subscriber := range []events.Subscriber{
		events.NewSubscriber(func(_ context.Context, event events.UpstreamRequest) error {
			capture.requests = append(capture.requests, event)
			return nil
		}),
		events.NewSubscriber(func(_ context.Context, event events.UpstreamFailover) error {
			capture.failovers = append(capture.failovers, event)
			return nil
		}),
	} {
		unsubscribe, err := subscriber.Subscribe(capture.bus)
		requireNoError(t, "subscribe to candidate events", err)
		t.Cleanup(unsubscribe)
	}
	return capture
}

func (c *distAttemptCapture) check(t *testing.T, steps []distAttemptStep, withMirror bool) {
	t.Helper()
	logs := c.logs.String()
	if payload := fmt.Sprint(logs, c.requests, c.failovers); strings.Contains(payload, "secret") {
		t.Fatalf("candidate telemetry leaked sensitive data: %s", payload)
	}
	if len(c.requests) != len(steps) || len(c.failovers) != len(steps)-1 {
		t.Fatalf("unexpected events: requests=%+v failovers=%+v", c.requests, c.failovers)
	}
	decoder := json.NewDecoder(strings.NewReader(logs))
	for index, step := range steps {
		request := c.requests[index]
		wantRequest := events.UpstreamRequest{
			Alias: "dist/gradle", Operation: "dist.fetch", Registry: []string{distPrimaryHost, distMirrorHost}[index],
			Method: http.MethodGet, Path: distTestTail, Status: step.status, Attempts: 1,
			Duration: request.Duration, Size: -1, Error: step.reason,
		}
		assert.Equal(t, wantRequest, request, "request event %d", index+1)
		assert.GreaterOrEqual(t, request.Duration, time.Duration(0), "request event %d", index+1)
		failoverReason := ""
		if index+1 < len(steps) {
			failoverReason = step.reason
			wantFailover := events.UpstreamFailover{
				Alias: request.Alias, Operation: request.Operation, Registry: request.Registry, Error: step.reason, HasNext: true,
			}
			assert.Equal(t, wantFailover, c.failovers[index])
		}
		checkDistAttemptLog(t, decoder, request, step.level, index+1, withMirror, failoverReason)
	}
	if decoder.More() {
		t.Errorf("unexpected extra candidate log: %s", logs)
	}
}

func checkDistAttemptLog(t *testing.T, decoder *json.Decoder, request events.UpstreamRequest, level string, index int, withMirror bool, failoverReason string) {
	t.Helper()
	var log map[string]any
	requireNoError(t, "decode candidate log", decoder.Decode(&log))
	count := 1
	if withMirror {
		count++
	}
	for key, want := range map[string]any{
		"msg": "dist upstream candidate attempted", "level": level, "alias": request.Alias,
		"operation": request.Operation, "registry": request.Registry, "method": request.Method, "path": request.Path,
		"attempt": float64(index), "candidate_count": float64(count), "status": float64(request.Status),
		"duration": float64(request.Duration), "error_kind": request.Error, "failover_reason": failoverReason,
	} {
		if got := log[key]; got != want {
			t.Errorf("candidate %d log %s=%v, want %v", index, key, got, want)
		}
	}
}
