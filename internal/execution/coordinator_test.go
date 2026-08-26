package execution

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/domain"
)

func TestCoordinatorBeginsAndCancelsExecution(t *testing.T) {
	t.Parallel()
	coordinator := NewCoordinator(context.Background())
	ctx, release, err := coordinator.Begin("req_1")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if !coordinator.Active("req_1") || coordinator.Count() != 1 {
		t.Fatal("execution not registered")
	}
	cause := errors.New("human takeover")
	if !coordinator.Cancel("req_1", cause) {
		t.Fatal("cancel returned false")
	}
	select {
	case <-ctx.Done():
		if !errors.Is(context.Cause(ctx), cause) {
			t.Fatalf("cause=%v", context.Cause(ctx))
		}
	case <-time.After(time.Second):
		t.Fatal("context not cancelled")
	}
	if coordinator.Active("req_1") || coordinator.Count() != 0 {
		t.Fatal("execution still active")
	}
}

func TestCoordinatorRejectsDuplicateExecution(t *testing.T) {
	t.Parallel()
	coordinator := NewCoordinator(context.Background())
	_, release, err := coordinator.Begin("req_1")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, _, err := coordinator.Begin("req_1"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate error=%v", err)
	}
}

func TestCoordinatorReleaseRemovesOwnership(t *testing.T) {
	t.Parallel()
	coordinator := NewCoordinator(context.Background())
	ctx, release, err := coordinator.Begin("req_1")
	if err != nil {
		t.Fatal(err)
	}
	release()
	if coordinator.Active("req_1") {
		t.Fatal("release retained execution")
	}
	select {
	case <-ctx.Done():
		if !errors.Is(ctx.Err(), context.Canceled) {
			t.Fatalf("release error=%v", ctx.Err())
		}
	case <-time.After(time.Second):
		t.Fatal("release did not close action context")
	}
}

func TestCoordinatorRootCancellationPropagates(t *testing.T) {
	root, cancel := context.WithCancel(context.Background())
	coordinator := NewCoordinator(root)
	ctx, release, err := coordinator.Begin("req_1")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	cancel()
	select {
	case <-ctx.Done():
		if !errors.Is(ctx.Err(), context.Canceled) {
			t.Fatalf("error=%v", ctx.Err())
		}
	case <-time.After(time.Second):
		t.Fatal("root cancellation did not propagate")
	}
}

func TestCoordinatorValidatesRequestID(t *testing.T) {
	t.Parallel()
	coordinator := NewCoordinator(nil)
	if _, _, err := coordinator.Begin(""); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("error=%v", err)
	}
	if coordinator.Cancel("missing", nil) {
		t.Fatal("missing execution cancelled")
	}
}
