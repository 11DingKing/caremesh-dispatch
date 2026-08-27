package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/audit"
	"github.com/11DingKing/caremesh-dispatch/internal/clock"
	"github.com/11DingKing/caremesh-dispatch/internal/domain"
	"github.com/11DingKing/caremesh-dispatch/internal/ids"
	"github.com/11DingKing/caremesh-dispatch/internal/security"
	"github.com/11DingKing/caremesh-dispatch/internal/storage"
)

type Service struct {
	store *storage.Store
	clock clock.Clock
	ttl   time.Duration
	audit *audit.Recorder
}

type LoginResult struct {
	Token     string           `json:"token"`
	ExpiresAt time.Time        `json:"expires_at"`
	Principal domain.Principal `json:"principal"`
}

func New(store *storage.Store, current clock.Clock, ttl time.Duration, recorder *audit.Recorder) *Service {
	return &Service{store: store, clock: current, ttl: ttl, audit: recorder}
}

func (s *Service) Login(ctx context.Context, email, password string) (LoginResult, error) {
	email = strings.TrimSpace(strings.ToLower(email))
	if email == "" || password == "" {
		return LoginResult{}, &domain.FieldError{Field: "credentials", Message: "email and password are required"}
	}
	user, err := s.store.UserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return LoginResult{}, domain.ErrUnauthenticated
		}
		return LoginResult{}, fmt.Errorf("load user: %w", err)
	}
	if !user.Active || security.VerifyPassword(user.PasswordHash, password) != nil {
		_ = s.audit.Record(ctx, domain.Principal{UserID: user.ID, Role: user.Role}, "session", "", "login", "denied", map[string]any{"email": email})
		return LoginResult{}, domain.ErrUnauthenticated
	}
	plain, digest, err := security.NewToken()
	if err != nil {
		return LoginResult{}, fmt.Errorf("generate session token: %w", err)
	}
	now := s.clock.Now()
	session := domain.Session{ID: ids.MustNew("ses"), UserID: user.ID, TokenHash: digest, CreatedAt: now, ExpiresAt: now.Add(s.ttl), LastSeenAt: now}
	if err := s.store.CreateSession(ctx, session); err != nil {
		return LoginResult{}, err
	}
	principal := domain.Principal{UserID: user.ID, SessionID: session.ID, Role: user.Role, Name: user.DisplayName}
	if err := s.audit.Record(ctx, principal, "session", session.ID, "login", "success", map[string]any{"expires_at": session.ExpiresAt}); err != nil {
		_ = s.store.RevokeSession(ctx, session.ID, now)
		return LoginResult{}, err
	}
	return LoginResult{Token: plain, ExpiresAt: session.ExpiresAt, Principal: principal}, nil
}

func (s *Service) Authenticate(ctx context.Context, token string) (domain.Principal, error) {
	if strings.TrimSpace(token) == "" {
		return domain.Principal{}, domain.ErrUnauthenticated
	}
	session, user, err := s.store.SessionByTokenHash(ctx, security.DigestToken(token))
	if err != nil {
		return domain.Principal{}, err
	}
	now := s.clock.Now()
	if err := session.Usable(now); err != nil {
		if errors.Is(err, domain.ErrExpired) {
			_ = s.store.RevokeSession(ctx, session.ID, now)
		}
		return domain.Principal{}, domain.ErrUnauthenticated
	}
	if !user.Active {
		return domain.Principal{}, domain.ErrUnauthenticated
	}
	if now.Sub(session.LastSeenAt) >= time.Minute {
		if err := s.store.TouchSession(ctx, session.ID, now); err != nil {
			return domain.Principal{}, err
		}
	}
	return domain.Principal{UserID: user.ID, SessionID: session.ID, Role: user.Role, Name: user.DisplayName}, nil
}

func (s *Service) Logout(ctx context.Context, principal domain.Principal) error {
	now := s.clock.Now()
	if err := s.store.RevokeSession(ctx, principal.SessionID, now); err != nil {
		return err
	}
	return s.audit.Record(ctx, principal, "session", principal.SessionID, "logout", "success", nil)
}

func (s *Service) Cleanup(ctx context.Context) (int64, error) {
	return s.store.DeleteExpiredSessions(ctx, s.clock.Now())
}
