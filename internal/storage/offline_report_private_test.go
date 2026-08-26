package storage

import (
	"context"
	"testing"

	"github.com/11DingKing/caremesh-dispatch/internal/domain"
)

func TestOfflineReportRollsBackWhenRescheduleCannotPersist(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, err := f.store.db.ExecContext(ctx, `CREATE TRIGGER reject_offline_reschedule BEFORE INSERT ON background_jobs WHEN NEW.kind='reschedule' BEGIN SELECT RAISE(ABORT, 'forced reschedule failure'); END`)
	if err != nil {
		t.Fatal(err)
	}
	_, reportErr := f.store.ReportOfflineAndReschedule(ctx, "dev_1", 1, 70, "zone_a", f.now)
	if reportErr == nil {
		t.Fatal("offline report unexpectedly succeeded")
	}
	device, err := f.store.DeviceByID(ctx, "dev_1")
	if err != nil {
		t.Fatal(err)
	}
	var jobs int
	if err := f.store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM background_jobs WHERE kind='reschedule'`).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	if device.Status != domain.DeviceOnline || device.Version != 1 || jobs != 0 {
		t.Fatalf("partial offline report device=%#v reschedule_jobs=%d", device, jobs)
	}
}
