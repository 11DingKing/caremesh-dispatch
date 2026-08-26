package auth

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/audit"
	"github.com/11DingKing/caremesh-dispatch/internal/clock"
	"github.com/11DingKing/caremesh-dispatch/internal/domain"
	"github.com/11DingKing/caremesh-dispatch/internal/requestctx"
	"github.com/11DingKing/caremesh-dispatch/internal/security"
	"github.com/11DingKing/caremesh-dispatch/internal/storage"
)

type authFixture struct {
	store   *storage.Store
	clock   *clock.Manual
	service *Service
	now     time.Time
}

func newAuthFixture(t *testing.T) authFixture {
	t.Helper()
	ctx := context.Background()
	store, err := storage.Open(ctx, filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Date(2026, 8, 26, 8, 0, 0, 0, time.UTC)
	manual := clock.NewManual(now)
	hash, err := security.HashPassword("valid-password-7")
	if err != nil {
		t.Fatal(err)
	}
	user := domain.User{ID: "usr_1", Email: "dispatcher@test", PasswordHash: hash, Role: domain.RoleDispatcher, DisplayName: "Dispatcher", Active: true, CreatedAt: now}
	if err := store.CreateUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	recorder := audit.New(store, manual.Now)
	service := New(store, manual, time.Hour, recorder)
	return authFixture{store: store, clock: manual, service: service, now: now}
}

func TestLoginAuthenticateLogoutLifecycle(t *testing.T) {
	f := newAuthFixture(t)
	ctx := requestctx.WithRequestID(context.Background(), "request-login")
	result, err := f.service.Login(ctx, " DISPATCHER@test ", "valid-password-7")
	if err != nil {
		t.Fatal(err)
	}
	if result.Token == "" || !result.ExpiresAt.Equal(f.now.Add(time.Hour)) {
		t.Fatalf("result=%#v", result)
	}
	if result.Principal.UserID != "usr_1" || result.Principal.Role != domain.RoleDispatcher || result.Principal.SessionID == "" {
		t.Fatalf("principal=%#v", result.Principal)
	}
	principal, err := f.service.Authenticate(ctx, result.Token)
	if err != nil {
		t.Fatal(err)
	}
	if principal != result.Principal {
		t.Fatalf("principal=%#v want %#v", principal, result.Principal)
	}
	if err := f.service.Logout(ctx, principal); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Authenticate(ctx, result.Token); !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("revoked auth=%v", err)
	}
	audits, err := f.store.ListAudits(ctx, "session", principal.SessionID, domain.Page{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(audits) != 2 {
		t.Fatalf("audits=%#v", audits)
	}
}

func TestLoginRejectsInvalidCredentials(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	cases := []struct {
		name, email, password string
		target                error
	}{{"empty", "", "", domain.ErrInvalid}, {"unknown", "missing@test", "valid-password-7", domain.ErrUnauthenticated}, {"wrong password", "dispatcher@test", "wrong-password-7", domain.ErrUnauthenticated}}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.service.Login(ctx, tc.email, tc.password)
			if !errors.Is(err, tc.target) {
				t.Fatalf("error=%v target=%v", err, tc.target)
			}
		})
	}
}

func TestSessionExpiresAndIsRevoked(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	result, err := f.service.Login(ctx, "dispatcher@test", "valid-password-7")
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(time.Hour)
	if _, err := f.service.Authenticate(ctx, result.Token); !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("expiry error=%v", err)
	}
	session, _, err := f.store.SessionByTokenHash(ctx, security.DigestToken(result.Token))
	if err != nil {
		t.Fatal(err)
	}
	if session.RevokedAt == nil {
		t.Fatal("expired session was not revoked")
	}
}

func TestAuthenticateTouchesOldSession(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	result, err := f.service.Login(ctx, "dispatcher@test", "valid-password-7")
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(2 * time.Minute)
	if _, err := f.service.Authenticate(ctx, result.Token); err != nil {
		t.Fatal(err)
	}
	session, _, err := f.store.SessionByTokenHash(ctx, security.DigestToken(result.Token))
	if err != nil {
		t.Fatal(err)
	}
	if !session.LastSeenAt.Equal(f.now.Add(2 * time.Minute)) {
		t.Fatalf("last seen=%v", session.LastSeenAt)
	}
}

func TestCleanupRemovesExpiredSessions(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	if _, err := f.service.Login(ctx, "dispatcher@test", "valid-password-7"); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(25 * time.Hour)
	deleted, err := f.service.Cleanup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 1 {
		t.Fatalf("deleted=%d", deleted)
	}
}
