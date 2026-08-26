package domain

import (
	"errors"
	"testing"
	"time"
)

func TestRolesAreValid(t *testing.T) {
	t.Parallel()
	valid := []Role{RoleGuardian, RoleCaregiver, RoleDispatcher, RoleAttendant, RoleMaintainer}
	for _, role := range valid {
		if !role.Valid() {
			t.Errorf("role %s should be valid", role)
		}
	}
	for _, role := range []Role{"", "admin", "robot", "viewer"} {
		if role.Valid() {
			t.Errorf("role %s should not be valid", role)
		}
	}
}

func TestRolePermissions(t *testing.T) {
	t.Parallel()
	cases := []struct {
		role    Role
		allowed []string
		denied  []string
	}{
		{RoleGuardian, []string{"request:create", "request:cancel", "request:read", "authorization:manage"}, []string{"request:assign", "request:takeover", "device:manage", "audit:read"}},
		{RoleCaregiver, []string{"request:create", "request:cancel", "request:read", "authorization:manage"}, []string{"request:risk", "request:assign", "request:arrive", "device:manage"}},
		{RoleDispatcher, []string{"request:create", "request:cancel", "request:read", "request:risk", "request:assign", "request:takeover", "request:review", "request:arrive", "request:execute", "request:handover", "device:manage", "device:report", "authorization:manage", "audit:read"}, nil},
		{RoleAttendant, []string{"request:arrive", "request:execute", "request:handover"}, []string{"request:create", "request:assign", "request:review", "device:manage", "audit:read"}},
		{RoleMaintainer, []string{"device:manage", "device:report"}, []string{"request:create", "request:cancel", "request:assign", "request:arrive", "audit:read"}},
	}
	for _, tc := range cases {
		for _, action := range tc.allowed {
			if !tc.role.Can(action) {
				t.Errorf("%s should allow %s", tc.role, action)
			}
			if err := Authorize(tc.role, action); err != nil {
				t.Errorf("Authorize %s %s: %v", tc.role, action, err)
			}
		}
		for _, action := range tc.denied {
			if tc.role.Can(action) {
				t.Errorf("%s should deny %s", tc.role, action)
			}
			err := Authorize(tc.role, action)
			if !errors.Is(err, ErrForbidden) {
				t.Errorf("deny %s %s error=%v", tc.role, action, err)
			}
		}
	}
}

func TestUnknownRoleIsDenied(t *testing.T) {
	t.Parallel()
	err := Authorize(Role("superuser"), "audit:read")
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("error=%v", err)
	}
	var permission *PermissionError
	if !errors.As(err, &permission) {
		t.Fatalf("expected PermissionError: %v", err)
	}
	if permission.Role != "superuser" || permission.Action != "audit:read" {
		t.Fatalf("permission=%#v", permission)
	}
}

func TestPrincipalRequireDelegatesToRole(t *testing.T) {
	t.Parallel()
	principal := Principal{UserID: "usr_dispatch", Role: RoleDispatcher}
	if err := principal.Require("request:assign"); err != nil {
		t.Fatalf("dispatcher denied: %v", err)
	}
	principal.Role = RoleGuardian
	if err := principal.Require("request:assign"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("guardian error=%v", err)
	}
}

func TestSessionUsableLifecycle(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 26, 8, 0, 0, 0, time.UTC)
	session := Session{ID: "ses_1", ExpiresAt: now.Add(time.Hour), CreatedAt: now, LastSeenAt: now}
	if err := session.Usable(now); err != nil {
		t.Fatalf("fresh session unusable: %v", err)
	}
	if err := session.Usable(now.Add(59 * time.Minute)); err != nil {
		t.Fatalf("pre-expiry unusable: %v", err)
	}
	if err := session.Usable(now.Add(time.Hour)); !errors.Is(err, ErrExpired) {
		t.Fatalf("expiry error=%v", err)
	}
	revoked := now.Add(time.Minute)
	session.RevokedAt = &revoked
	if err := session.Usable(now.Add(2 * time.Minute)); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("revoked error=%v", err)
	}
}
