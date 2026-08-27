package execution_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/execution"
)

func TestRootCancellationStopsEveryRegisteredDeviceAction(t *testing.T) {
	root, stop := context.WithCancelCause(context.Background())
	coordinator := execution.NewCoordinator(root)

	first, releaseFirst, err := coordinator.Begin("req-guidance-first")
	if err != nil {
		t.Fatalf("begin first device action: %v", err)
	}
	defer releaseFirst()
	second, releaseSecond, err := coordinator.Begin("req-delivery-later")
	if err != nil {
		t.Fatalf("begin later device action: %v", err)
	}
	defer releaseSecond()

	shutdown := errors.New("caremesh process shutdown")
	stop(shutdown)
	select {
	case <-first.Done():
		if !errors.Is(context.Cause(first), shutdown) {
			t.Fatalf("first device action cause=%v", context.Cause(first))
		}
	case <-time.After(250 * time.Millisecond):
		t.Fatal("first device action survived root cancellation")
	}
	select {
	case <-second.Done():
		if !errors.Is(context.Cause(second), shutdown) {
			t.Fatalf("later device action cause=%v", context.Cause(second))
		}
	case <-time.After(250 * time.Millisecond):
		t.Fatal("later device action survived root cancellation")
	}
}
