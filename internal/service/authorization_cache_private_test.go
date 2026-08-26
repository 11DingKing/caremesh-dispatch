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

func TestRevokedAuthorizationCannotCreateFromCachedGrant(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 27, 2, 0, 0, 0, time.UTC)
	store, err := storage.Open(ctx, filepath.Join(t.TempDir(), "caremesh.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	actor := domain.Principal{UserID: "usr_caregiver", Role: domain.RoleCaregiver}
	user := domain.User{ID: actor.UserID, Email: "caregiver@test", PasswordHash: "hash", Role: actor.Role, DisplayName: "Caregiver", Active: true, CreatedAt: now}
	if err := store.CreateUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSubject(ctx, "sub_1", "subject-1", "Subject", true, now); err != nil {
		t.Fatal(err)
	}
	for _, zone := range []domain.RestrictedZone{
		{ID: "zone_lobby", Name: "Lobby", MinimumRiskLevel: domain.RiskLow, Active: true},
		{ID: "zone_care", Name: "Care", MinimumRiskLevel: domain.RiskMedium, Active: true},
	} {
		if err := store.CreateZone(ctx, zone); err != nil {
			t.Fatal(err)
		}
	}
	authorization := domain.Authorization{
		ID: "auth_1", SubjectID: "sub_1", GrantedBy: actor.UserID,
		Scope: []domain.RequestKind{domain.KindCompanion}, ZoneIDs: []string{"zone_lobby", "zone_care"},
		ValidFrom: now.Add(-time.Hour), ValidUntil: now.Add(24 * time.Hour), Reason: "care plan", CreatedAt: now,
	}
	if err := store.CreateAuthorization(ctx, authorization); err != nil {
		t.Fatal(err)
	}

	service := NewRequests(store, clock.NewManual(now), nil)
	input := CreateRequestInput{
		SubjectID: "sub_1", AuthorizationID: "auth_1", Kind: domain.KindCompanion,
		Priority: domain.PriorityRoutine, OriginZone: "zone_lobby", DestinationZone: "zone_care",
		WindowStart: now.Add(time.Hour), WindowEnd: now.Add(2 * time.Hour), Notes: "morning companion visit",
	}
	if _, replay, err := service.Create(ctx, actor, "before-revoke-1", input); err != nil || replay {
		t.Fatalf("initial create replay=%v error=%v", replay, err)
	}
	if err := store.RevokeAuthorization(ctx, authorization.ID, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	_, _, err = service.Create(ctx, actor, "after-revoke-22", input)
	if !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("create after revocation error=%v, want forbidden", err)
	}
}
