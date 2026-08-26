package worker

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/clock"
	"github.com/11DingKing/caremesh-dispatch/internal/domain"
	"github.com/11DingKing/caremesh-dispatch/internal/storage"
)

func TestHandlerFailureLeavesJobAvailableForRetry(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 27, 10, 0, 0, 0, time.UTC)
	store, err := storage.Open(ctx, t.TempDir()+"/caremesh.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	job := domain.Job{Kind: domain.JobReschedule, AggregateID: "req_route_blocked", IdempotencyKey: "reschedule:req_route_blocked:1", Payload: `{"cause":"route_blocked"}`, Status: domain.JobPending, MaxAttempts: 3, AvailableAt: now, CreatedAt: now, UpdatedAt: now}
	if err := store.EnqueueJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	current := clock.NewManual(now)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	worker := New(store, current, "worker-a", time.Millisecond, 10*time.Second, logger)
	handlerFailure := errors.New("route planner temporarily unavailable")
	if err := worker.Register(domain.JobReschedule, HandlerFunc(func(context.Context, domain.Job) error {
		return handlerFailure
	})); err != nil {
		t.Fatal(err)
	}
	if err := worker.ProcessOne(ctx); !errors.Is(err, handlerFailure) {
		t.Fatalf("ProcessOne error=%v, want handler failure", err)
	}
	current.Advance(2 * time.Second)
	retry, err := store.ClaimJob(ctx, "worker-b", current.Now(), 10*time.Second)
	if err != nil {
		t.Fatalf("failed job was not available for retry: %v", err)
	}
	if retry.AggregateID != job.AggregateID || retry.Status != domain.JobLeased || retry.Attempts != 2 {
		t.Fatalf("retry job=%#v", retry)
	}
}
