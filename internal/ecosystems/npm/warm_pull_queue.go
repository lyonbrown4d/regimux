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

type warmPullKey struct {
	pull   meta.PullKey
	alias  string
	accept string
}

type warmPullQueue struct {
	bus      events.Bus
	recorder clientPullBatchRecorder
	logger   *slog.Logger
	mu       sync.Mutex
	pending  map[warmPullKey]meta.ClientPullBatch
	stop     chan struct{}
	done     chan struct{}
	stopping bool
	cancel   context.CancelFunc
}

func newWarmPullQueue(parent context.Context, recorder clientPullBatchRecorder, bus events.Bus, logger *slog.Logger) *warmPullQueue {
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	queue := &warmPullQueue{
		recorder: recorder,
		bus:      bus,
		logger:   logger,
		pending:  make(map[warmPullKey]meta.ClientPullBatch),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
		cancel:   cancel,
	}
	go queue.run(ctx)
	return queue
}

func (q *warmPullQueue) submit(key warmPullKey, at time.Time) bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	batch, exists := q.pending[key]
	if q.stopping || !exists && len(q.pending) >= maxPendingWarmPullKeys {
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
	q.pending[key] = batch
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
		case <-q.stop:
			q.flush(ctx)
			return
		case <-ticker.C:
			q.flush(ctx)
		}
	}
}

func (q *warmPullQueue) flush(ctx context.Context) {
	pending := q.takePending()
	if len(pending) == 0 {
		return
	}
	writers := pool.New().WithMaxGoroutines(warmPullWriteConcurrency)
	for key, batch := range pending {
		if ctx.Err() != nil {
			break
		}
		writers.Go(func() { q.write(ctx, key, batch) })
	}
	writers.Wait()
}

func (q *warmPullQueue) takePending() map[warmPullKey]meta.ClientPullBatch {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) == 0 {
		return nil
	}
	pending := q.pending
	q.pending = make(map[warmPullKey]meta.ClientPullBatch)
	return pending
}

func (q *warmPullQueue) write(ctx context.Context, key warmPullKey, batch meta.ClientPullBatch) {
	writeCtx, cancel := context.WithTimeout(ctx, warmPullWriteTimeout)
	err := q.recorder.RecordClientPullBatch(writeCtx, key.pull, batch)
	cancel()
	if err != nil {
		q.logger.WarnContext(ctx, "record npm warm pulls failed", "alias", key.alias, "package", key.pull.Repository, "count", batch.Count, "error", err)
	}
	refreshCtx, cancelRefresh := context.WithTimeout(ctx, warmPullWriteTimeout)
	defer cancelRefresh()
	err = events.Publish(refreshCtx, q.bus, events.ArtifactPulled{
		Ecosystem: ecosystemNPM, Kind: routeMetadata, Alias: key.alias,
		Repository: key.pull.Repository, Reference: key.pull.Reference, Accept: key.accept,
		Status: cacheHit, Occurrences: batch.Count,
	})
	if err != nil {
		q.logger.WarnContext(refreshCtx, "queue npm warm pull refresh failed", "alias", key.alias, "package", key.pull.Repository, "error", err)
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
	if !q.stopping {
		q.stopping = true
		close(q.stop)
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
