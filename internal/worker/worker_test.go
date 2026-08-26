package worker

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/clock"
	"github.com/11DingKing/caremesh-dispatch/internal/domain"
	"github.com/11DingKing/caremesh-dispatch/internal/storage"
)

func newWorkerFixture(t *testing.T) (*storage.Store, *clock.Manual, *Worker) {
	t.Helper()
	store, err := storage.Open(context.Background(), filepath.Join(t.TempDir(), "worker.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	manual := clock.NewManual(time.Date(2026, 8, 26, 8, 0, 0, 0, time.UTC))
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return store, manual, New(store, manual, "worker-test", 10*time.Millisecond, time.Second, logger)
}

func enqueue(t *testing.T, store *storage.Store, now time.Time, key string, max int) {
	t.Helper()
	err := store.EnqueueJob(context.Background(), domain.Job{Kind: domain.JobNotify, AggregateID: "req_1", IdempotencyKey: key, Payload: `{"event":"test"}`, Status: domain.JobPending, MaxAttempts: max, AvailableAt: now, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
}

func TestProcessOneCompletesJob(t *testing.T) {
	store, manual, worker := newWorkerFixture(t)
	enqueue(t, store, manual.Now(), "job-success", 3)
	var calls atomic.Int32
	if err := worker.Register(domain.JobNotify, HandlerFunc(func(ctx context.Context, job domain.Job) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		calls.Add(1)
		if job.AggregateID != "req_1" {
			t.Errorf("aggregate=%s", job.AggregateID)
		}
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	if err := worker.ProcessOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls=%d", calls.Load())
	}
	if err := worker.ProcessOne(context.Background()); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("second process=%v", err)
	}
}

func TestProcessOneRetriesThenSucceeds(t *testing.T) {
	store, manual, worker := newWorkerFixture(t)
	enqueue(t, store, manual.Now(), "job-retry", 3)
	var calls atomic.Int32
	temporary := errors.New("temporary route service error")
	if err := worker.Register(domain.JobNotify, HandlerFunc(func(context.Context, domain.Job) error {
		if calls.Add(1) == 1 {
			return temporary
		}
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	if err := worker.ProcessOne(context.Background()); !errors.Is(err, temporary) {
		t.Fatalf("first error=%v", err)
	}
	if err := worker.ProcessOne(context.Background()); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("early retry=%v", err)
	}
	manual.Advance(time.Second)
	if err := worker.ProcessOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("calls=%d", calls.Load())
	}
}

func TestProcessOneHonorsCancellation(t *testing.T) {
	_, _, worker := newWorkerFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := worker.ProcessOne(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("error=%v", err)
	}
}

func TestRegisterGuardsDuplicateAndNilHandlers(t *testing.T) {
	_, _, worker := newWorkerFixture(t)
	handler := HandlerFunc(func(context.Context, domain.Job) error { return nil })
	if err := worker.Register(domain.JobNotify, nil); err == nil {
		t.Fatal("nil handler accepted")
	}
	if err := worker.Register(domain.JobNotify, handler); err != nil {
		t.Fatal(err)
	}
	if err := worker.Register(domain.JobNotify, handler); err == nil {
		t.Fatal("duplicate handler accepted")
	}
}

func TestRunStopsWhenContextIsCancelled(t *testing.T) {
	_, _, worker := newWorkerFixture(t)
	if err := worker.Register(domain.JobNotify, HandlerFunc(func(context.Context, domain.Job) error { return nil })); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("run error=%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("worker did not stop")
	}
}
