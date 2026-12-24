package npm

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/lyonbrown4d/regimux/internal/events"
	"github.com/lyonbrown4d/regimux/internal/store/meta"
	"github.com/sourcegraph/conc/pool"
)

const (
	maxPendingWarmPullKeys   = 256
	warmPullFlushInterval    = 20 * time.Millisecond
	warmPullWriteConcurrency = 4
	warmPullWriteTimeout     = 5 * time.Second
)

type clientPullBatchRecorder interface {
	RecordClientPullBatch(context.Context, meta.PullKey, meta.ClientPullBatch) error
}

type warmPullQueue struct {
	bus      events.Bus
	recorder clientPullBatchRecorder
	logger   *slog.Logger
	mu       sync.Mutex
	pending  map[pullTarget]meta.ClientPullBatch
	drain    chan map[pullTarget]meta.ClientPullBatch
	done     chan struct{}
	cancel   context.CancelFunc
}

func newWarmPullQueue(parent context.Context, recorder clientPullBatchRecorder, bus events.Bus, logger *slog.Logger) *warmPullQueue {
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	queue := &warmPullQueue{
		recorder: recorder,
		bus:      bus,
		logger:   logger,
		pending:  make(map[pullTarget]meta.ClientPullBatch),
		drain:    make(chan map[pullTarget]meta.ClientPullBatch, 1),
		done:     make(chan struct{}),
		cancel:   cancel,
	}
	go queue.run(ctx)
	return queue
}

func (q *warmPullQueue) submit(target pullTarget, at time.Time) bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	batch, exists := q.pending[target]
	if q.pending == nil || !exists && len(q.pending) >= maxPendingWarmPullKeys {
		return false
	}
	if !exists {
		batch.FirstAt, batch.LastAt = at, at
	}
	if at.Before(batch.FirstAt) {
		batch.FirstAt = at
	}
	if at.After(batch.LastAt) {
		batch.LastAt = at
	}
	batch.Count++
	q.pending[target] = batch
	return true
}

func (q *warmPullQueue) run(ctx context.Context) {
	defer close(q.done)
	defer q.cancel()
	ticker := time.NewTicker(warmPullFlushInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case pending := <-q.drain:
			q.flush(ctx, pending)
			return
		case <-ticker.C:
			q.flush(ctx, q.takePending())
		}
	}
}

func (q *warmPullQueue) flush(ctx context.Context, pending map[pullTarget]meta.ClientPullBatch) {
	if len(pending) == 0 {
		return
	}
	writers := pool.New().WithMaxGoroutines(warmPullWriteConcurrency)
	for target, batch := range pending {
		if ctx.Err() != nil {
			break
		}
		writers.Go(func() { q.write(ctx, target, batch) })
	}
	writers.Wait()
}

func (q *warmPullQueue) takePending() map[pullTarget]meta.ClientPullBatch {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) == 0 {
		return nil
	}
	pending := q.pending
	q.pending = make(map[pullTarget]meta.ClientPullBatch)
	return pending
}

func (q *warmPullQueue) write(ctx context.Context, target pullTarget, batch meta.ClientPullBatch) {
	writeCtx, cancel := context.WithTimeout(ctx, warmPullWriteTimeout)
	err := q.recorder.RecordClientPullBatch(writeCtx, target.key(), batch)
	cancel()
	if err != nil {
		q.logger.WarnContext(ctx, "record npm warm pulls failed", "alias", target.alias, "package", target.repository, "count", batch.Count, "error", err)
	}
	refreshCtx, cancelRefresh := context.WithTimeout(ctx, warmPullWriteTimeout)
	defer cancelRefresh()
	err = events.Publish(refreshCtx, q.bus, target.artifactEvent(cacheHit, batch.Count))
	if err != nil {
		q.logger.WarnContext(refreshCtx, "queue npm warm pull refresh failed", "alias", target.alias, "package", target.repository, "error", err)
	}
}

// Start starts the background recorder before the service handles requests.
func (s *Service) Start(ctx context.Context) error {
	if s == nil || s.warmPulls != nil {
		return nil
	}
	if recorder, ok := s.metadata.(clientPullBatchRecorder); ok {
		s.warmPulls = newWarmPullQueue(ctx, recorder, s.events, s.logger)
	}
	return nil
}

// Close drains pending warm-cache pull counts and refresh observations.
func (s *Service) Close(ctx context.Context) error {
	if s == nil || s.warmPulls == nil {
		return nil
	}
	q := s.warmPulls
	q.mu.Lock()
	if q.pending != nil {
		// A nil map stops admission. The worker owns the final batch after this send.
		q.drain <- q.pending
		q.pending = nil
	}
	q.mu.Unlock()
	select {
	case <-q.done:
		return nil
	case <-ctx.Done():
		q.cancel()
		return wrapError(ctx.Err(), "drain npm warm pull counts")
	}
}
