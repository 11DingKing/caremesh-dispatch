package service

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/clock"
	"github.com/11DingKing/caremesh-dispatch/internal/domain"
	"github.com/11DingKing/caremesh-dispatch/internal/execution"
	"github.com/11DingKing/caremesh-dispatch/internal/storage"
)

func TestCancelRollsBackWhenCompensationQueueRejectsJob(t *testing.T) {
	ctx := context.Background()
	databasePath := filepath.Join(t.TempDir(), "cancel-atomicity.db")
	store, err := storage.Open(ctx, databasePath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	now := time.Date(2026, 8, 27, 11, 0, 0, 0, time.UTC)
	dispatcher := domain.Principal{UserID: "usr_dispatcher", Role: domain.RoleDispatcher, Name: "Dispatcher"}
	if err := store.CreateUser(ctx, domain.User{
		ID: dispatcher.UserID, Email: "dispatcher@test", PasswordHash: "unused",
		Role: dispatcher.Role, DisplayName: dispatcher.Name, Active: true, CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSubject(ctx, "sub_cancel", "protected-cancel", "Cancel Subject", true, now); err != nil {
		t.Fatal(err)
	}
	zone := domain.RestrictedZone{ID: "zone_cancel", Name: "Cancel Zone", MinimumRiskLevel: domain.RiskLow, Active: true}
	if err := store.CreateZone(ctx, zone); err != nil {
		t.Fatal(err)
	}
	authorization := domain.Authorization{
		ID: "auth_cancel", SubjectID: "sub_cancel", GrantedBy: dispatcher.UserID,
		Scope: []domain.RequestKind{domain.KindGuidance}, ZoneIDs: []string{zone.ID},
		ValidFrom: now.Add(-time.Hour), ValidUntil: now.Add(time.Hour), Reason: "active guidance",
		CreatedAt: now,
	}
	if err := store.CreateAuthorization(ctx, authorization); err != nil {
		t.Fatal(err)
	}
	request := domain.ServiceRequest{
		ID: "req_cancel", SubjectID: authorization.SubjectID, CreatedBy: dispatcher.UserID,
		AuthorizationID: authorization.ID, Kind: domain.KindGuidance, Status: domain.StatusExecuting,
		Priority: domain.PriorityImportant, Risk: domain.RiskMedium,
		OriginZone: zone.ID, DestinationZone: zone.ID,
		WindowStart: now.Add(-time.Minute), WindowEnd: now.Add(30 * time.Minute),
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}
	_, _, err = store.CreateRequest(ctx, storage.CreateRequestParams{
		Request: request, Actor: dispatcher, RequestID: "http-create",
		Idempotency: storage.IdempotencyRecord{
			ActorID: dispatcher.UserID, Method: "POST", Path: "/v1/requests", Key: "cancel-fixture-key",
			RequestHash: "cancel-fixture-hash", StatusCode: 201, CreatedAt: now, ExpiresAt: now.Add(time.Hour),
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	coordinator := execution.NewCoordinator(context.Background())
	executionContext, release, err := coordinator.Begin(request.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	service := NewRequests(store, clock.NewManual(now), coordinator)

	triggerDB, err := sql.Open("sqlite", "file:"+databasePath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = triggerDB.Close() })
	_, err = triggerDB.ExecContext(ctx, `CREATE TRIGGER reject_cancel_job
		BEFORE INSERT ON background_jobs WHEN NEW.kind = 'compensate'
		BEGIN SELECT RAISE(FAIL, 'compensation queue unavailable'); END`)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := service.Cancel(ctx, dispatcher, request.ID, request.Version, "guardian withdrew consent"); err == nil {
		t.Fatal("cancel unexpectedly succeeded while compensation queue was unavailable")
	}
	got, err := store.RequestByID(ctx, request.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != domain.StatusExecuting || got.Version != request.Version || got.CancelledAt != nil {
		t.Fatalf("failed cancel changed request: status=%s version=%d cancelled_at=%v", got.Status, got.Version, got.CancelledAt)
	}
	if jobs, err := store.CountRows(ctx, "background_jobs"); err != nil || jobs != 0 {
		t.Fatalf("background job count=%d err=%v", jobs, err)
	}
	if events, err := store.CountRows(ctx, "request_events"); err != nil || events != 1 {
		t.Fatalf("request event count=%d err=%v", events, err)
	}
	if audits, err := store.ListAudits(ctx, "service_request", request.ID, domain.Page{Limit: 10}); err != nil || len(audits) != 1 {
		t.Fatalf("request audits=%d err=%v", len(audits), err)
	}
	if !coordinator.Active(request.ID) {
		t.Fatal("failed cancel released the active execution")
	}
	select {
	case <-executionContext.Done():
		t.Fatalf("failed cancel stopped execution: %v", context.Cause(executionContext))
	default:
	}
}
