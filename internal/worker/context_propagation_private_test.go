package worker

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/domain"
)

func TestProcessOnePropagatesParentCancellationToHandler(t *testing.T) {
	store, manual, worker := newWorkerFixture(t)
	enqueue(t, store, manual.Now(), "context-propagation", 3)
	handlerDone := make(chan error, 1)
	if err := worker.Register(domain.JobNotify, HandlerFunc(func(ctx context.Context, _ domain.Job) error {
		<-ctx.Done()
		handlerDone <- ctx.Err()
		return ctx.Err()
	})); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	processDone := make(chan error, 1)
	go func() { processDone <- worker.ProcessOne(ctx) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case handlerErr := <-handlerDone:
		if !errors.Is(handlerErr, context.Canceled) {
			t.Fatalf("handler error=%v", handlerErr)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("handler did not observe parent cancellation")
	}
	select {
	case <-processDone:
	case <-time.After(time.Second):
		t.Fatal("ProcessOne did not return after cancellation")
	}
}
