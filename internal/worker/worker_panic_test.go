package worker_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/lyonbrown4d/regimux/internal/worker"
)

func TestRunIOFailFastReturnsTaskPanic(t *testing.T) {
	t.Parallel()

	pools := worker.NewPoolsConfig(1, 1, slog.New(slog.DiscardHandler))
	defer pools.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	err := pools.RunIOFailFast(ctx, taskList{
		func(context.Context) error {
			panic("boom")
		},
	})
	if err == nil {
		t.Fatal("RunIOFailFast() error = nil, want panic error")
	}
	if !strings.Contains(err.Error(), "worker task panicked: boom") {
		t.Fatalf("RunIOFailFast() error = %q", err)
	}
}
