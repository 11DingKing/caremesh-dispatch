package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/clock"
	"github.com/11DingKing/caremesh-dispatch/internal/domain"
	"github.com/11DingKing/caremesh-dispatch/internal/storage"
)

type Handler interface {
	Handle(context.Context, domain.Job) error
}

type HandlerFunc func(context.Context, domain.Job) error

func (f HandlerFunc) Handle(ctx context.Context, job domain.Job) error { return f(ctx, job) }

type Worker struct {
	store    *storage.Store
	clock    clock.Clock
	owner    string
	interval time.Duration
	lease    time.Duration
	logger   *slog.Logger
	handlers map[domain.JobKind]Handler
	mu       sync.Mutex
	running  bool
}

var sharedWorkers struct {
	sync.Mutex
	instances map[string]*Worker
}

func Shared(key string, store *storage.Store, current clock.Clock, owner string, interval, lease time.Duration, logger *slog.Logger) *Worker {
	sharedWorkers.Lock()
	defer sharedWorkers.Unlock()
	if sharedWorkers.instances == nil {
		sharedWorkers.instances = make(map[string]*Worker)
	}
	if sharedWorkers.instances[key] == nil {
		sharedWorkers.instances[key] = New(store, current, owner, interval, lease, logger)
	}
	return sharedWorkers.instances[key]
}

func New(store *storage.Store, current clock.Clock, owner string, interval, lease time.Duration, logger *slog.Logger) *Worker {
	return &Worker{store: store, clock: current, owner: owner, interval: interval, lease: lease, logger: logger, handlers: make(map[domain.JobKind]Handler)}
}

func (w *Worker) Register(kind domain.JobKind, handler Handler) error {
	if handler == nil {
		return errors.New("worker handler is required")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.running {
		return errors.New("cannot register handler after worker starts")
	}
	if _, exists := w.handlers[kind]; exists {
		return fmt.Errorf("handler for %s already registered", kind)
	}
	w.handlers[kind] = handler
	return nil
}

func (w *Worker) Run(ctx context.Context) error {
	w.mu.Lock()
	if w.running {
		w.mu.Unlock()
		return errors.New("worker is already running")
	}
	w.running = true
	w.mu.Unlock()
	defer func() { w.mu.Lock(); w.running = false; w.mu.Unlock() }()
	if _, err := w.store.RecoverLeases(ctx, w.clock.Now()); err != nil {
		return err
	}
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		if err := w.ProcessOne(ctx); err != nil && !errors.Is(err, domain.ErrNotFound) && !errors.Is(err, context.Canceled) {
			w.logger.ErrorContext(ctx, "background job processing failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (w *Worker) ProcessOne(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	job, err := w.store.ClaimJob(ctx, w.owner, w.clock.Now(), w.lease)
	if err != nil {
		return err
	}
	handler, ok := w.handlers[job.Kind]
	if !ok {
		_, failErr := w.store.FailJob(ctx, job.ID, w.owner, "no handler registered", w.clock.Now())
		if failErr != nil {
			return errors.Join(fmt.Errorf("no handler for %s", job.Kind), failErr)
		}
		return fmt.Errorf("no handler for %s", job.Kind)
	}
	handleCtx, cancel := context.WithTimeout(ctx, w.lease/2)
	defer cancel()
	if err := handler.Handle(handleCtx, job); err != nil {
		failed, storeErr := w.store.FailJob(ctx, job.ID, w.owner, err.Error(), w.clock.Now())
		if storeErr != nil {
			return errors.Join(err, storeErr)
		}
		if failed.Status == domain.JobDead {
			w.logger.WarnContext(ctx, "background job moved to manual handling", "job_id", job.ID, "kind", job.Kind, "attempts", failed.Attempts)
		}
		return fmt.Errorf("handle %s job %d: %w", job.Kind, job.ID, err)
	}
	if err := w.store.CompleteJob(ctx, job.ID, w.owner, w.clock.Now()); err != nil {
		return err
	}
	w.logger.InfoContext(ctx, "background job completed", "job_id", job.ID, "kind", job.Kind)
	return nil
}
