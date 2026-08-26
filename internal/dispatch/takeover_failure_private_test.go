package dispatch

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/clock"
	"github.com/11DingKing/caremesh-dispatch/internal/domain"
	"github.com/11DingKing/caremesh-dispatch/internal/execution"
	"github.com/11DingKing/caremesh-dispatch/internal/storage"
)

func TestRejectedTakeoverKeepsActiveExecution(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 27, 9, 0, 0, 0, time.UTC)
	store, err := storage.Open(ctx, t.TempDir()+"/caremesh.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	dispatcher := domain.Principal{UserID: "usr_dispatcher", Role: domain.RoleDispatcher}
	for _, user := range []domain.User{
		{ID: dispatcher.UserID, Email: "dispatcher@example.test", PasswordHash: "unused", Role: dispatcher.Role, DisplayName: "调度员", Active: true, CreatedAt: now},
	} {
		if err := store.CreateUser(ctx, user); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.CreateSubject(ctx, "sub_1", "subject-1", "服务对象", false, now); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateZone(ctx, domain.RestrictedZone{ID: "zone_1", Name: "大厅", MinimumRiskLevel: domain.RiskLow, Active: true}); err != nil {
		t.Fatal(err)
	}
	authz := domain.Authorization{ID: "auth_1", SubjectID: "sub_1", GrantedBy: dispatcher.UserID, Scope: []domain.RequestKind{domain.KindGuidance}, ZoneIDs: []string{"zone_1"}, ValidFrom: now.Add(-time.Hour), ValidUntil: now.Add(time.Hour), Reason: "现场服务", CreatedAt: now}
	if err := store.CreateAuthorization(ctx, authz); err != nil {
		t.Fatal(err)
	}
	request := domain.ServiceRequest{ID: "req_1", SubjectID: "sub_1", CreatedBy: dispatcher.UserID, AuthorizationID: authz.ID, Kind: domain.KindGuidance, Status: domain.StatusAuthorized, Priority: domain.PriorityImportant, Risk: domain.RiskPending, OriginZone: "zone_1", DestinationZone: "zone_1", WindowStart: now, WindowEnd: now.Add(30 * time.Minute), Version: 1, CreatedAt: now, UpdatedAt: now}
	_, _, err = store.CreateRequest(ctx, storage.CreateRequestParams{Request: request, Actor: dispatcher, Idempotency: storage.IdempotencyRecord{ActorID: dispatcher.UserID, Method: "POST", Path: "/v1/requests", Key: "takeover-case", RequestHash: "hash", StatusCode: 201, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}})
	if err != nil {
		t.Fatal(err)
	}
	for _, transition := range []struct {
		version int64
		to      domain.RequestStatus
	}{
		{1, domain.StatusRiskAssessed},
		{2, domain.StatusQueued},
		{3, domain.StatusAssigned},
		{4, domain.StatusArrived},
		{5, domain.StatusExecuting},
	} {
		if _, err := store.TransitionRequest(ctx, storage.TransitionParams{RequestID: request.ID, Actor: dispatcher, ExpectedVersion: transition.version, To: transition.to, Risk: domain.RiskLow, Reason: "advance fixture", At: now}); err != nil {
			t.Fatal(err)
		}
	}

	coordinator := execution.NewCoordinator(ctx)
	runCtx, release, err := coordinator.Begin(request.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	service := New(store, clock.NewManual(now), coordinator)
	_, err = service.Takeover(ctx, dispatcher, request.ID, 5, "页面版本已经过期")
	if !errors.Is(err, domain.ErrVersion) {
		t.Fatalf("takeover error=%v, want version conflict", err)
	}
	if !coordinator.Active(request.ID) {
		t.Fatal("rejected takeover removed the active execution")
	}
	select {
	case <-runCtx.Done():
		t.Fatalf("rejected takeover cancelled downstream work: %v", context.Cause(runCtx))
	default:
	}
	stored, err := store.RequestByID(ctx, request.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != domain.StatusExecuting || stored.Version != 6 {
		t.Fatalf("request changed after rejected takeover: %#v", stored)
	}
}
