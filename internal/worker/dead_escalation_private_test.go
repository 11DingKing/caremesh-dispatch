package worker

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/domain"
)

func TestTimedOutFinalAttemptCreatesHumanEscalation(t *testing.T) {
	store, manual, worker := newWorkerFixture(t)
	enqueue(t, store, manual.Now(), "final-timeout", 1)
	if err := worker.Register(domain.JobNotify, HandlerFunc(func(ctx context.Context, _ domain.Job) error {
		<-ctx.Done()
		return ctx.Err()
	})); err != nil {
		t.Fatal(err)
	}
	err := worker.ProcessOne(context.Background())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ProcessOne error=%v", err)
	}
	escalation, claimErr := store.ClaimJob(context.Background(), "human-worker", manual.Now(), time.Minute)
	if claimErr != nil {
		t.Fatalf("human escalation was not queued: %v", claimErr)
	}
	if escalation.Kind != domain.JobHumanEscalate || escalation.AggregateID != "req_1" {
		t.Fatalf("escalation=%#v", escalation)
	}
}
