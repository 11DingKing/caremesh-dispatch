package worker

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/domain"
)

func TestTimedOutHandlerReleasesJobForRetry(t *testing.T) {
	store, manual, worker := newWorkerFixture(t)
	enqueue(t, store, manual.Now(), "context-retry", 3)
	if err := worker.Register(domain.JobNotify, HandlerFunc(func(ctx context.Context, _ domain.Job) error {
		<-ctx.Done()
		return ctx.Err()
	})); err != nil {
		t.Fatal(err)
	}
	err := worker.ProcessOne(context.Background())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("handler error=%v", err)
	}
	recovered, err := store.RecoverLeases(context.Background(), manual.Now().Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if recovered != 0 {
		t.Fatalf("recovered leases=%d, failure path left a lease for shutdown recovery", recovered)
	}
	claimed, err := store.ClaimJob(context.Background(), "retry-worker", manual.Now().Add(2*time.Second), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if claimed.Status != domain.JobLeased || claimed.Attempts != 2 || claimed.LeaseOwner != "retry-worker" {
		t.Fatalf("claimed retry job=%#v", claimed)
	}
}
