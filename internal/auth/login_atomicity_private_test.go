package auth

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/11DingKing/caremesh-dispatch/internal/audit"
	"github.com/11DingKing/caremesh-dispatch/internal/clock"
	"github.com/11DingKing/caremesh-dispatch/internal/domain"
	"github.com/11DingKing/caremesh-dispatch/internal/requestctx"
	"github.com/11DingKing/caremesh-dispatch/internal/security"
	"github.com/11DingKing/caremesh-dispatch/internal/storage"
)

func TestLoginAuditFailureLeavesNoUsableSession(t *testing.T) {
	ctx := requestctx.WithRequestID(context.Background(), "login-atomic-private")
	path := filepath.Join(t.TempDir(), "auth.db")
	store, err := storage.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Date(2026, 8, 27, 8, 0, 0, 0, time.UTC)
	hash, err := security.HashPassword("valid-password-7")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateUser(ctx, domain.User{ID: "usr_1", Email: "care@test", PasswordHash: hash, Role: domain.RoleCaregiver, DisplayName: "Care", Active: true, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	probe, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer probe.Close()
	if _, err := probe.ExecContext(ctx, `CREATE TRIGGER reject_login_audit BEFORE INSERT ON audits WHEN NEW.action='login' BEGIN SELECT RAISE(ABORT, 'forced audit failure'); END`); err != nil {
		t.Fatal(err)
	}
	service := New(store, clock.NewManual(now), time.Hour, audit.New(store, func() time.Time { return now }))
	if _, err := service.Login(ctx, "care@test", "valid-password-7"); err == nil {
		t.Fatal("login unexpectedly succeeded")
	}
	var usable int
	if err := probe.QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions WHERE revoked_at IS NULL AND expires_at > ?`, now.Format(time.RFC3339Nano)).Scan(&usable); err != nil {
		t.Fatal(err)
	}
	if usable != 0 {
		t.Fatalf("failed login left %d usable session(s)", usable)
	}
}
