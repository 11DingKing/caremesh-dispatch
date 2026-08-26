package dispatch_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/11DingKing/caremesh-dispatch/internal/clock"
	"github.com/11DingKing/caremesh-dispatch/internal/dispatch"
	"github.com/11DingKing/caremesh-dispatch/internal/domain"
	"github.com/11DingKing/caremesh-dispatch/internal/requestctx"
	"github.com/11DingKing/caremesh-dispatch/internal/storage"
)

func TestFailedAssignmentLeavesNoReservationAndCanRetry(t *testing.T) {
	t.Parallel()
	ctx := requestctx.WithRequestID(context.Background(), "http-private-assignment")
	now := time.Date(2026, 8, 27, 8, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "assignment.db")
	store, err := storage.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	dispatcher := domain.Principal{UserID: "usr_dispatch", Role: domain.RoleDispatcher, Name: "调度员"}
	if err := store.CreateUser(ctx, domain.User{ID: dispatcher.UserID, Email: "dispatch@example.test", PasswordHash: "unused", Role: dispatcher.Role, DisplayName: dispatcher.Name, Active: true, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSubject(ctx, "sub_1", "ward-1", "服务对象", false, now); err != nil {
		t.Fatal(err)
	}
	for _, zone := range []domain.RestrictedZone{
		{ID: "zone_a", Name: "起点区域", MinimumRiskLevel: domain.RiskLow, Active: true},
		{ID: "zone_b", Name: "目的区域", MinimumRiskLevel: domain.RiskLow, Active: true},
	} {
		if err := store.CreateZone(ctx, zone); err != nil {
			t.Fatal(err)
		}
	}
	authorization := domain.Authorization{ID: "aut_1", SubjectID: "sub_1", GrantedBy: dispatcher.UserID, Scope: []domain.RequestKind{domain.KindGuidance}, ZoneIDs: []string{"zone_a", "zone_b"}, ValidFrom: now.Add(-time.Hour), ValidUntil: now.Add(time.Hour), Reason: "现场引导授权", CreatedAt: now}
	if err := store.CreateAuthorization(ctx, authorization); err != nil {
		t.Fatal(err)
	}
	request := domain.ServiceRequest{ID: "req_1", SubjectID: "sub_1", CreatedBy: dispatcher.UserID, AuthorizationID: authorization.ID, Kind: domain.KindGuidance, Status: domain.StatusAuthorized, Priority: domain.PriorityRoutine, Risk: domain.RiskPending, OriginZone: "zone_a", DestinationZone: "zone_b", WindowStart: now.Add(10 * time.Minute), WindowEnd: now.Add(40 * time.Minute), Version: 1, CreatedAt: now, UpdatedAt: now}
	_, _, err = store.CreateRequest(ctx, storage.CreateRequestParams{Request: request, Actor: dispatcher, RequestID: requestctx.RequestID(ctx), Idempotency: storage.IdempotencyRecord{ActorID: dispatcher.UserID, Method: "POST", Path: "/v1/requests", Key: "private-assignment", RequestHash: "hash", StatusCode: 201, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.TransitionRequest(ctx, storage.TransitionParams{RequestID: request.ID, Actor: dispatcher, ExpectedVersion: 1, To: domain.StatusRiskAssessed, Risk: domain.RiskLow, Reason: "risk assessed", RequestIDHeader: requestctx.RequestID(ctx), At: now}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.TransitionRequest(ctx, storage.TransitionParams{RequestID: request.ID, Actor: dispatcher, ExpectedVersion: 2, To: domain.StatusQueued, Reason: "queued", RequestIDHeader: requestctx.RequestID(ctx), At: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateDevice(ctx, domain.Device{ID: "dev_1", Label: "引导机器人", Capabilities: []string{string(domain.KindGuidance)}, Status: domain.DeviceOnline, BatteryPercent: 90, CurrentZone: "zone_a", Version: 1, LastSeenAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}

	probe, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = probe.Close() })
	_, err = probe.ExecContext(ctx, `CREATE TRIGGER reject_assignment_transition BEFORE UPDATE OF status ON service_requests WHEN NEW.status='assigned' BEGIN SELECT RAISE(ABORT, 'forced assignment transition failure'); END`)
	if err != nil {
		t.Fatal(err)
	}

	service := dispatch.New(store, clock.NewManual(now), nil)
	_, assignErr := service.Assign(ctx, dispatcher, request.ID, dispatch.AssignInput{DeviceID: "dev_1", RequestVersion: 3, DeviceVersion: 1})
	if assignErr == nil {
		t.Fatal("assignment unexpectedly succeeded while transition trigger was active")
	}
	var activeReservations int
	if err := probe.QueryRowContext(ctx, `SELECT COUNT(*) FROM assignments WHERE request_id=? AND active=1`, request.ID).Scan(&activeReservations); err != nil {
		t.Fatal(err)
	}
	if _, err := probe.ExecContext(ctx, `DROP TRIGGER reject_assignment_transition`); err != nil {
		t.Fatal(err)
	}
	_, retryErr := service.Assign(ctx, dispatcher, request.ID, dispatch.AssignInput{DeviceID: "dev_1", RequestVersion: 3, DeviceVersion: 1})
	if activeReservations != 0 || retryErr != nil {
		t.Fatalf("failed assignment leaked %d active reservation(s); retry error=%v", activeReservations, retryErr)
	}
	if errors.Is(assignErr, domain.ErrConflict) {
		t.Fatalf("first failure was resource conflict, want storage transition failure: %v", assignErr)
	}
}
