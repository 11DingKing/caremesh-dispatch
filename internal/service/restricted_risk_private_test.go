package service

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/clock"
	"github.com/11DingKing/caremesh-dispatch/internal/domain"
	"github.com/11DingKing/caremesh-dispatch/internal/storage"
)

func TestRejectedRestrictedZoneRiskLeavesRequestAuthorized(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 27, 3, 0, 0, 0, time.UTC)
	store, err := storage.Open(ctx, filepath.Join(t.TempDir(), "caremesh.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	guardian := domain.Principal{UserID: "usr_guardian", Role: domain.RoleGuardian}
	dispatcher := domain.Principal{UserID: "usr_dispatcher", Role: domain.RoleDispatcher}
	for _, user := range []domain.User{
		{ID: guardian.UserID, Email: "guardian@test", PasswordHash: "hash", Role: guardian.Role, DisplayName: "Guardian", Active: true, CreatedAt: now},
		{ID: dispatcher.UserID, Email: "dispatcher@test", PasswordHash: "hash", Role: dispatcher.Role, DisplayName: "Dispatcher", Active: true, CreatedAt: now},
	} {
		if err := store.CreateUser(ctx, user); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.CreateSubject(ctx, "sub_1", "subject-1", "Subject", true, now); err != nil {
		t.Fatal(err)
	}
	for _, zone := range []domain.RestrictedZone{
		{ID: "zone_lobby", Name: "Lobby", MinimumRiskLevel: domain.RiskLow, Active: true},
		{ID: "zone_care", Name: "Care", RequiresEscort: true, MinimumRiskLevel: domain.RiskMedium, Active: true},
	} {
		if err := store.CreateZone(ctx, zone); err != nil {
			t.Fatal(err)
		}
	}
	authorization := domain.Authorization{ID: "auth_1", SubjectID: "sub_1", GrantedBy: guardian.UserID, Scope: []domain.RequestKind{domain.KindGuidance}, ZoneIDs: []string{"zone_lobby", "zone_care"}, ValidFrom: now.Add(-time.Hour), ValidUntil: now.Add(24 * time.Hour), Reason: "care plan", CreatedAt: now}
	if err := store.CreateAuthorization(ctx, authorization); err != nil {
		t.Fatal(err)
	}
	request := domain.ServiceRequest{ID: "req_1", SubjectID: "sub_1", CreatedBy: guardian.UserID, AuthorizationID: authorization.ID, Kind: domain.KindGuidance, Status: domain.StatusAuthorized, Priority: domain.PriorityRoutine, Risk: domain.RiskPending, OriginZone: "zone_lobby", DestinationZone: "zone_care", WindowStart: now.Add(time.Hour), WindowEnd: now.Add(2 * time.Hour), Version: 1, CreatedAt: now, UpdatedAt: now}
	idempotency := storage.IdempotencyRecord{ActorID: guardian.UserID, Method: "POST", Path: "/v1/requests", Key: "restricted-risk-1", RequestHash: "request-hash", StatusCode: 201, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
	if _, _, err := store.CreateRequest(ctx, storage.CreateRequestParams{Request: request, Actor: guardian, RequestID: "http-create", Idempotency: idempotency}); err != nil {
		t.Fatal(err)
	}

	service := NewRequests(store, clock.NewManual(now), nil)
	_, err = service.AssessRisk(ctx, dispatcher, request.ID, RiskInput{Risk: domain.RiskLow, ExpectedVersion: request.Version, Reason: "initial remote review"})
	if !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("low assessment error=%v, want conflict", err)
	}
	stored, err := store.RequestByID(ctx, request.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != domain.StatusAuthorized || stored.Risk != domain.RiskPending || stored.Version != request.Version {
		t.Fatalf("rejected assessment changed request: %#v", stored)
	}
}
