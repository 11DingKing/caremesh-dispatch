package domain

import (
	"errors"
	"testing"
	"time"
)

func availableDevice(now time.Time) Device {
	return Device{ID: "dev_1", Capabilities: []string{"guidance", "delivery"}, Status: DeviceOnline, BatteryPercent: 80, CurrentZone: "zone_a", Version: 1, LastSeenAt: now}
}

func TestDeviceAvailability(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 26, 8, 0, 0, 0, time.UTC)
	if err := availableDevice(now).Available(KindGuidance, 25, now); err != nil {
		t.Fatalf("device unavailable: %v", err)
	}
	cases := []struct {
		name    string
		mutate  func(*Device)
		kind    RequestKind
		minimum int
		reason  string
	}{
		{"offline", func(d *Device) { d.Status = DeviceOffline }, KindGuidance, 25, "not online"},
		{"maintenance", func(d *Device) { d.Status = DeviceMaintenance }, KindGuidance, 25, "not online"},
		{"low battery", func(d *Device) { d.BatteryPercent = 24 }, KindGuidance, 25, "battery"},
		{"stale heartbeat", func(d *Device) { d.LastSeenAt = now.Add(-3 * time.Minute) }, KindGuidance, 25, "heartbeat"},
		{"missing capability", func(d *Device) { d.Capabilities = []string{"inspection"} }, KindDelivery, 25, "capability"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			device := availableDevice(now)
			tc.mutate(&device)
			err := device.Available(tc.kind, tc.minimum, now)
			if !errors.Is(err, ErrConflict) {
				t.Fatalf("error=%v", err)
			}
		})
	}
}

func TestAllCapabilityAllowsEveryKind(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	device := availableDevice(now)
	device.Capabilities = []string{"all"}
	for _, kind := range []RequestKind{KindCompanion, KindGuidance, KindDelivery, KindInspection} {
		if err := device.Available(kind, 10, now); err != nil {
			t.Errorf("kind %s: %v", kind, err)
		}
	}
}

func TestAuthorizationAllowsScopeZonesAndTime(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 26, 8, 0, 0, 0, time.UTC)
	auth := Authorization{ID: "auth_1", Scope: []RequestKind{KindGuidance, KindCompanion}, ZoneIDs: []string{"zone_a", "zone_b"}, ValidFrom: now.Add(-time.Hour), ValidUntil: now.Add(time.Hour)}
	if err := auth.Allows(KindGuidance, []string{"zone_a", "zone_b"}, now); err != nil {
		t.Fatalf("valid auth rejected: %v", err)
	}
	if err := auth.Allows(KindDelivery, []string{"zone_a"}, now); !errors.Is(err, ErrForbidden) {
		t.Fatalf("scope error=%v", err)
	}
	if err := auth.Allows(KindGuidance, []string{"zone_c"}, now); !errors.Is(err, ErrConflict) {
		t.Fatalf("zone error=%v", err)
	}
	if err := auth.Allows(KindGuidance, []string{"zone_a"}, now.Add(2*time.Hour)); !errors.Is(err, ErrExpired) {
		t.Fatalf("expiry error=%v", err)
	}
	if err := auth.Allows(KindGuidance, []string{"zone_a"}, now.Add(-2*time.Hour)); !errors.Is(err, ErrExpired) {
		t.Fatalf("early error=%v", err)
	}
	revoked := now
	auth.RevokedAt = &revoked
	if err := auth.Allows(KindGuidance, []string{"zone_a"}, now); !errors.Is(err, ErrForbidden) {
		t.Fatalf("revoked error=%v", err)
	}
}

func TestWindowsOverlapBoundaries(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, 8, 26, 8, 0, 0, 0, time.UTC)
	cases := []struct {
		name                       string
		aStart, aEnd, bStart, bEnd time.Time
		overlap                    bool
	}{
		{"same", base, base.Add(time.Hour), base, base.Add(time.Hour), true},
		{"contained", base, base.Add(2 * time.Hour), base.Add(30 * time.Minute), base.Add(time.Hour), true},
		{"touching end", base, base.Add(time.Hour), base.Add(time.Hour), base.Add(2 * time.Hour), false},
		{"before", base, base.Add(time.Hour), base.Add(2 * time.Hour), base.Add(3 * time.Hour), false},
		{"partial", base, base.Add(2 * time.Hour), base.Add(time.Hour), base.Add(3 * time.Hour), true},
	}
	for _, tc := range cases {
		if got := WindowsOverlap(tc.aStart, tc.aEnd, tc.bStart, tc.bEnd); got != tc.overlap {
			t.Errorf("%s=%v want %v", tc.name, got, tc.overlap)
		}
	}
}

func TestJobRetryDelayAndExhaustion(t *testing.T) {
	t.Parallel()
	cases := []struct {
		attempt int
		delay   time.Duration
	}{{0, time.Second}, {1, time.Second}, {2, 2 * time.Second}, {3, 4 * time.Second}, {5, 16 * time.Second}, {9, 128 * time.Second}}
	for _, tc := range cases {
		job := Job{Attempts: tc.attempt, MaxAttempts: 5}
		if got := job.RetryDelay(); got != tc.delay {
			t.Errorf("attempt %d delay=%v want %v", tc.attempt, got, tc.delay)
		}
	}
	if (Job{Attempts: 4, MaxAttempts: 5}).Exhausted() {
		t.Fatal("attempt 4 should not be exhausted")
	}
	if !(Job{Attempts: 5, MaxAttempts: 5}).Exhausted() {
		t.Fatal("attempt 5 should be exhausted")
	}
}

func TestPageNormalize(t *testing.T) {
	t.Parallel()
	page := (Page{}).Normalize()
	if page.Limit != 25 || page.Offset != 0 || page.Sort != "created_at" || page.Order != "desc" {
		t.Fatalf("defaults=%#v", page)
	}
	page = (Page{Limit: 500, Offset: -3, Sort: "priority", Order: "asc"}).Normalize()
	if page.Limit != 100 || page.Offset != 0 || page.Sort != "priority" || page.Order != "asc" {
		t.Fatalf("normalized=%#v", page)
	}
	page = (Page{Limit: 10, Offset: 20, Order: "sideways"}).Normalize()
	if page.Limit != 10 || page.Offset != 20 || page.Order != "desc" {
		t.Fatalf("normalized=%#v", page)
	}
}
