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

func TestCompletedHandlerIsSettledBeforeLeaseCanRedeliver(t *testing.T) {
	ctx := context.Background()
	store, err := storage.Open(ctx, filepath.Join(t.TempDir(), "worker.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Date(2026, 8, 27, 1, 0, 0, 0, time.UTC)
	manual := clock.NewManual(now)
	job := domain.Job{Kind: domain.JobNotify, AggregateID: "req_deadline", IdempotencyKey: "notify-deadline", Payload: `{"event":"completed"}`, Status: domain.JobPending, MaxAttempts: 3, AvailableAt: now, CreatedAt: now, UpdatedAt: now}
	if err := store.EnqueueJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	first := New(store, manual, "worker-first", time.Millisecond, 40*time.Millisecond, logger)
	var deliveries atomic.Int32
	if err := first.Register(domain.JobNotify, HandlerFunc(func(handlerCtx context.Context, _ domain.Job) error {
		<-handlerCtx.Done()
		deliveries.Add(1)
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	if err := first.ProcessOne(ctx); err != nil {
		t.Fatalf("completed handler was not durably settled: %v", err)
	}

	manual.Advance(time.Second)
	second := New(store, manual, "worker-second", time.Millisecond, 40*time.Millisecond, logger)
	if err := second.Register(domain.JobNotify, HandlerFunc(func(context.Context, domain.Job) error {
		deliveries.Add(1)
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	if err := second.ProcessOne(ctx); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("settled notification became eligible for redelivery: %v", err)
	}
	if got := deliveries.Load(); got != 1 {
		t.Fatalf("notification delivery count=%d", got)
	}
}
