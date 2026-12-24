package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/panjf2000/ants/v2"
	"github.com/samber/oops"
	concpool "github.com/sourcegraph/conc/pool"
)

type Pools struct {
	logger     *slog.Logger
	ioPool     *ants.Pool
	leasePool  *ants.Pool
	accessPool *ants.Pool
}

func NewPoolsConfig(ioConcurrency, leaseConcurrency int, logger *slog.Logger) *Pools {
	if logger == nil {
		logger = slog.Default()
	}
	logger = logger.With("component", "worker")
	logger.Info("creating worker pools",
		"io_concurrency", ioConcurrency,
		"lease_concurrency", leaseConcurrency,
	)
	return &Pools{
		logger:     logger,
		ioPool:     newPool(ioConcurrency, logger.With("type", "io")),
		leasePool:  newPool(leaseConcurrency, logger.With("type", "lease"), ants.WithNonblocking(true)),
		accessPool: newPool(min(ioConcurrency, 4), logger.With("type", "access"), ants.WithNonblocking(true)),
	}
}

func (p *Pools) IOPool() *ants.Pool {
	if p == nil {
		return nil
	}
	return p.ioPool
}

// RunIOAllSettled collects task errors and falls back to sequential execution
// when the IO pool is disabled.
func (p *Pools) RunIOAllSettled(ctx context.Context, tasks TaskIterable) error {
	if pool := p.IOPool(); pool != nil {
		return runTasks(ctx, pool, tasks, false)
	}
	return runAllSettledSequential(ctx, tasks)
}

// RunIOAllSettledConcurrent runs every task and collects errors. Without an
// IO pool the tasks still run concurrently.
func (p *Pools) RunIOAllSettledConcurrent(ctx context.Context, tasks TaskIterable) error {
	return runTasks(ctx, p.IOPool(), tasks, false)
}

// RunIOFailFast runs tasks concurrently and cancels siblings when a task fails.
func (p *Pools) RunIOFailFast(ctx context.Context, tasks TaskIterable) error {
	return runTasks(ctx, p.IOPool(), tasks, true)
}

func (p *Pools) LeasePool() *ants.Pool {
	if p == nil {
		return nil
	}
	return p.leasePool
}

func (p *Pools) Close() {
	if p == nil {
		return
	}
	p.logger.Info("closing worker pools")
	p.closeAccessPool()
	if p.ioPool != nil {
		p.ioPool.Release()
		p.ioPool = nil
	}
	if p.leasePool != nil {
		p.leasePool.Release()
		p.leasePool = nil
	}
}

func newPool(size int, logger *slog.Logger, options ...ants.Option) *ants.Pool {
	if size <= 0 {
		if logger != nil {
			logger.Info("worker pool disabled", "size", size)
		}
		return nil
	}
	options = append(options, ants.WithPanicHandler(func(recovered any) {
		if logger == nil {
			return
		}
		logger.Error("worker pool task panicked", "panic", recovered)
	}))
	pool, err := ants.NewPool(size, options...)
	if err != nil {
		if logger != nil {
			logger.Error("create worker pool failed", "size", size, "error", err)
		}
		return nil
	}
	if logger != nil {
		logger.Info("worker pool created", "size", size)
	}
	return pool
}

// TaskIterable is any ordered collection of worker tasks.
type TaskIterable interface {
	Len() int
	Range(fn func(index int, task func(context.Context) error) bool)
}

func runTasks(ctx context.Context, pool *ants.Pool, tasks TaskIterable, failFast bool) error {
	if tasks == nil || tasks.Len() == 0 {
		return nil
	}
	if ctx == nil {
		return oops.Errorf("worker context is required")
	}

	runtime := newConcContextPool(ctx, pool)
	if failFast {
		runtime.WithCancelOnError().WithFirstError()
	}
	tasks.Range(func(_ int, task func(context.Context) error) bool {
		runtime.Go(func(taskCtx context.Context) error {
			return runOne(taskCtx, pool, task)
		})
		return true
	})
	if err := runtime.Wait(); err != nil {
		return oops.Wrapf(err, "run worker tasks")
	}
	return nil
}

func runAllSettledSequential(ctx context.Context, tasks TaskIterable) error {
	if tasks == nil || tasks.Len() == 0 {
		return nil
	}
	if ctx == nil {
		return oops.Errorf("worker context is required")
	}

	var runErr error
	tasks.Range(func(_ int, task func(context.Context) error) bool {
		if err := runOne(ctx, nil, task); err != nil {
			runErr = errors.Join(runErr, err)
		}
		return true
	})
	if runErr != nil {
		return oops.Wrapf(runErr, "run sequential worker tasks")
	}
	return nil
}

func newConcContextPool(ctx context.Context, pool *ants.Pool) *concpool.ContextPool {
	runtimePool := concpool.New().WithContext(ctx)
	if pool != nil {
		limit := pool.Cap()
		if limit > 0 {
			runtimePool.WithMaxGoroutines(limit)
		}
	}
	return runtimePool
}

func runOne(ctx context.Context, pool *ants.Pool, task func(context.Context) error) error {
	if task == nil {
		return nil
	}
	if pool == nil {
		return runInline(ctx, task)
	}
	return runPooled(ctx, pool, task)
}

func runInline(ctx context.Context, task func(context.Context) error) error {
	if err := task(ctx); err != nil {
		return oops.Wrapf(err, "run inline worker task")
	}
	return nil
}

func runPooled(ctx context.Context, pool *ants.Pool, task func(context.Context) error) error {
	done := make(chan error, 1)
	if err := pool.Submit(func() {
		var taskErr error
		defer func() {
			if recovered := recover(); recovered != nil {
				taskErr = fmt.Errorf("worker task panicked: %v", recovered)
			}
			done <- taskErr
		}()
		taskErr = task(ctx)
	}); err != nil {
		return oops.Wrapf(err, "submit worker task")
	}

	select {
	case err := <-done:
		if err != nil {
			return oops.Wrapf(err, "run pooled worker task")
		}
		return nil
	case <-ctx.Done():
		return oops.Wrapf(ctx.Err(), "wait worker task")
	}
}
