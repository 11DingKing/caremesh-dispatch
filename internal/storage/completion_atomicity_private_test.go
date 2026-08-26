package storage

import (
	"context"
	"strings"
	"testing"

	"github.com/11DingKing/caremesh-dispatch/internal/domain"
)

func TestCompletionFailurePreservesExecutingRequestAndAssignment(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	queued := f.queueRequest(t, "req_completion_atomic", f.now.Add(2*testHour))
	assignment := domain.Assignment{
		ID: "asn_completion_atomic", RequestID: queued.ID, DeviceID: "dev_1",
		AssignedBy: f.dispatcher.UserID, WindowStart: queued.WindowStart,
		WindowEnd: queued.WindowEnd, Active: true, Version: 1, CreatedAt: f.now,
	}
	if _, err := f.store.AssignDevice(ctx, AssignParams{
		Assignment: assignment, Actor: f.dispatcher, RequestVersion: queued.Version,
		DeviceVersion: 1, RequestID: "http-assign-completion", At: f.now,
	}); err != nil {
		t.Fatal(err)
	}
	arrived, err := f.store.TransitionRequest(ctx, TransitionParams{
		RequestID: queued.ID, Actor: f.dispatcher, ExpectedVersion: 4,
		To: domain.StatusArrived, Reason: "arrived", RequestIDHeader: "http-arrive", At: f.now,
	})
	if err != nil {
		t.Fatal(err)
	}
	executing, err := f.store.TransitionRequest(ctx, TransitionParams{
		RequestID: queued.ID, Actor: f.dispatcher, ExpectedVersion: arrived.Version,
		To: domain.StatusExecuting, Reason: "started", RequestIDHeader: "http-start", At: f.now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.db.ExecContext(ctx, `CREATE TRIGGER reject_completion_job BEFORE INSERT ON background_jobs BEGIN SELECT RAISE(FAIL, 'notification store unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	job := domain.Job{
		Kind: domain.JobNotify, AggregateID: queued.ID,
		IdempotencyKey: "complete:" + queued.ID + ":" + strings.TrimSpace("6"),
		Payload:        `{"event":"completed"}`, Status: domain.JobPending, MaxAttempts: 5,
		AvailableAt: f.now, CreatedAt: f.now, UpdatedAt: f.now,
	}
	params := TransitionParams{
		RequestID: queued.ID, Actor: f.dispatcher, ExpectedVersion: executing.Version,
		To: domain.StatusCompleted, Reason: "service completed safely",
		RequestIDHeader: "http-complete", At: f.now,
	}
	if _, err := f.store.CompleteRequest(ctx, params, job); err == nil {
		t.Fatal("completion unexpectedly succeeded while notification persistence was unavailable")
	}
	requestAfterFailure, err := f.store.RequestByID(ctx, queued.ID)
	if err != nil {
		t.Fatal(err)
	}
	if requestAfterFailure.Status != domain.StatusExecuting || requestAfterFailure.Version != executing.Version {
		t.Fatalf("failed completion changed request: status=%s version=%d", requestAfterFailure.Status, requestAfterFailure.Version)
	}
	deviceAfterFailure, err := f.store.DeviceByID(ctx, "dev_1")
	if err != nil {
		t.Fatal(err)
	}
	if deviceAfterFailure.Status != domain.DeviceAssigned {
		t.Fatalf("failed completion released device: status=%s", deviceAfterFailure.Status)
	}
	if jobs, err := f.store.CountRows(ctx, "background_jobs"); err != nil || jobs != 0 {
		t.Fatalf("failed completion jobs=%d err=%v", jobs, err)
	}
	if _, err := f.store.db.ExecContext(ctx, `DROP TRIGGER reject_completion_job`); err != nil {
		t.Fatal(err)
	}
	completed, err := f.store.CompleteRequest(ctx, params, job)
	if err != nil {
		t.Fatalf("normal completion failed: %v", err)
	}
	if completed.Status != domain.StatusCompleted {
		t.Fatalf("normal completion status=%s", completed.Status)
	}
	deviceAfterSuccess, err := f.store.DeviceByID(ctx, "dev_1")
	if err != nil {
		t.Fatal(err)
	}
	if deviceAfterSuccess.Status != domain.DeviceOnline {
		t.Fatalf("normal completion retained device: status=%s", deviceAfterSuccess.Status)
	}
	if jobs, err := f.store.CountRows(ctx, "background_jobs"); err != nil || jobs != 1 {
		t.Fatalf("normal completion jobs=%d err=%v", jobs, err)
	}
}

const testHour = 60 * 60 * 1e9
