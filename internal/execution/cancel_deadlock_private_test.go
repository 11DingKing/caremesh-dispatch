package execution

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestCancelReturnsWithoutCoordinatorDeadlock(t *testing.T) {
	coordinator := NewCoordinator(context.Background())
	_, _, err := coordinator.Begin("req_deadlock")
	if err != nil {
		t.Fatal(err)
	}
	cancelDone := make(chan bool, 1)
	go func() { cancelDone <- coordinator.Cancel("req_deadlock", errors.New("human takeover: route blocked")) }()
	select {
	case cancelled := <-cancelDone:
		if !cancelled {
			t.Fatal("active execution was not cancelled")
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("Cancel deadlocked while removing active execution")
	}
}
