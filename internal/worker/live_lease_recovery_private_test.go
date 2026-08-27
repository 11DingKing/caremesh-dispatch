package worker

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/clock"
	"github.com/11DingKing/caremesh-dispatch/internal/domain"
	"github.com/11DingKing/caremesh-dispatch/internal/storage"
)

func TestReplicaStartupDoesNotRecoverLiveOwnerLease(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 27, 4, 0, 0, 0, time.UTC)
	store, err := storage.Open(ctx, filepath.Join(t.TempDir(), "caremesh.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	job := domain.Job{Kind: domain.JobNotify, AggregateID: "req_1", IdempotencyKey: "notify-live-lease", Payload: `{}`, Status: domain.JobPending, MaxAttempts: 5, AvailableAt: now, CreatedAt: now, UpdatedAt: now}
	if err := store.EnqueueJob(ctx, job); err != nil {
		t.Fatal(err)
	}

	manual := clock.NewManual(now)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	first := New(store, manual, "caremesh-main", time.Hour, time.Minute, logger)
	if err := first.Register(domain.JobNotify, HandlerFunc(func(context.Context, domain.Job) error {
		close(firstStarted)
		<-releaseFirst
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	firstDone := make(chan error, 1)
	go func() { firstDone <- first.ProcessOne(ctx) }()
	<-firstStarted

	secondStarted := make(chan struct{})
	second := New(store, manual, "caremesh-main", time.Hour, time.Minute, logger)
	if err := second.Register(domain.JobNotify, HandlerFunc(func(context.Context, domain.Job) error {
		close(secondStarted)
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	secondCtx, cancelSecond := context.WithCancel(ctx)
	secondDone := make(chan error, 1)
	go func() { secondDone <- second.Run(secondCtx) }()

	select {
	case <-secondStarted:
		close(releaseFirst)
		cancelSecond()
		<-firstDone
		<-secondDone
		t.Fatal("second replica executed a job whose lease was still live")
	case <-time.After(250 * time.Millisecond):
		close(releaseFirst)
		cancelSecond()
		if err := <-firstDone; err != nil {
			t.Fatalf("first worker completion error: %v", err)
		}
		<-secondDone
	}
}
