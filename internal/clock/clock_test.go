package clock

import (
	"sync"
	"testing"
	"time"
)

func TestManualClockLifecycle(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 8, 26, 8, 0, 0, 123, time.FixedZone("CST", 8*3600))
	manual := NewManual(start)
	if !manual.Now().Equal(start.UTC()) {
		t.Fatalf("now=%v", manual.Now())
	}
	after := manual.Advance(90 * time.Minute)
	if !after.Equal(start.UTC().Add(90 * time.Minute)) {
		t.Fatalf("after=%v", after)
	}
	replacement := start.Add(24 * time.Hour)
	manual.Set(replacement)
	if !manual.Now().Equal(replacement.UTC()) {
		t.Fatalf("set=%v", manual.Now())
	}
}

func TestManualClockConcurrentReads(t *testing.T) {
	start := time.Date(2026, 8, 26, 0, 0, 0, 0, time.UTC)
	manual := NewManual(start)
	var group sync.WaitGroup
	for index := 0; index < 20; index++ {
		group.Add(1)
		go func() {
			defer group.Done()
			for iteration := 0; iteration < 100; iteration++ {
				_ = manual.Now()
			}
		}()
	}
	for index := 0; index < 10; index++ {
		manual.Advance(time.Second)
	}
	group.Wait()
	if manual.Now() != start.Add(10*time.Second) {
		t.Fatalf("now=%v", manual.Now())
	}
}

func TestRealClockReturnsUTCNearNow(t *testing.T) {
	t.Parallel()
	before := time.Now().UTC()
	got := (Real{}).Now()
	after := time.Now().UTC()
	if got.Location() != time.UTC {
		t.Fatalf("location=%v", got.Location())
	}
	if got.Before(before) || got.After(after) {
		t.Fatalf("got=%v range=%v..%v", got, before, after)
	}
}
