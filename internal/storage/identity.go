package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/domain"
)

func (s *Store) CreateUser(ctx context.Context, user domain.User) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO users(id,email,password_hash,role,display_name,active,created_at) VALUES(?,?,?,?,?,?,?)`,
		user.ID, strings.ToLower(user.Email), user.PasswordHash, user.Role, user.DisplayName, boolInt(user.Active), formatTime(user.CreatedAt))
	if err != nil {
		return fmt.Errorf("create user: %w", err)
	}
	return nil
}

func (s *Store) UserByEmail(ctx context.Context, email string) (domain.User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT id,email,password_hash,role,display_name,active,created_at FROM users WHERE email = ? COLLATE NOCASE`, strings.TrimSpace(email)))
}

func (s *Store) UserByID(ctx context.Context, id string) (domain.User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT id,email,password_hash,role,display_name,active,created_at FROM users WHERE id = ?`, id))
}

func scanUser(row *sql.Row) (domain.User, error) {
	var user domain.User
	var active int
	var created string
	if err := row.Scan(&user.ID, &user.Email, &user.PasswordHash, &user.Role, &user.DisplayName, &active, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.User{}, domain.ErrNotFound
		}
		return domain.User{}, fmt.Errorf("scan user: %w", err)
	}
	user.Active = active == 1
	var err error
	user.CreatedAt, err = parseTime(created)
	return user, err
}

func (s *Store) CreateSession(ctx context.Context, session domain.Session) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO sessions(id,user_id,token_hash,created_at,expires_at,revoked_at,last_seen_at) VALUES(?,?,?,?,?,?,?)`,
		session.ID, session.UserID, session.TokenHash, formatTime(session.CreatedAt), formatTime(session.ExpiresAt), nil, formatTime(session.LastSeenAt))
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

func (s *Store) CreateLoginSession(ctx context.Context, session domain.Session, principal domain.Principal, requestID string) error {
	if err := s.CreateSession(ctx, session); err != nil {
		return err
	}
	record := domain.AuditRecord{ActorID: principal.UserID, ActorRole: principal.Role, ObjectType: "session", ObjectID: session.ID, Action: "login", Result: "success", RequestID: requestID, Metadata: `{}`, CreatedAt: session.CreatedAt}
	if err := s.WriteAudit(ctx, record); err != nil {
		return fmt.Errorf("write login audit: %w", err)
	}
	return nil
}

func (s *Store) SessionByTokenHash(ctx context.Context, hash string) (domain.Session, domain.User, error) {
	row := s.db.QueryRowContext(ctx, `SELECT s.id,s.user_id,s.token_hash,s.created_at,s.expires_at,s.revoked_at,s.last_seen_at,
        u.id,u.email,u.password_hash,u.role,u.display_name,u.active,u.created_at
        FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=?`, hash)
	var session domain.Session
	var user domain.User
	var sessionCreated, expires, lastSeen, userCreated string
	var revoked sql.NullString
	var active int
	if err := row.Scan(&session.ID, &session.UserID, &session.TokenHash, &sessionCreated, &expires, &revoked, &lastSeen,
		&user.ID, &user.Email, &user.PasswordHash, &user.Role, &user.DisplayName, &active, &userCreated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.Session{}, domain.User{}, domain.ErrUnauthenticated
		}
		return domain.Session{}, domain.User{}, fmt.Errorf("scan session: %w", err)
	}
	var err error
	if session.CreatedAt, err = parseTime(sessionCreated); err != nil {
		return domain.Session{}, domain.User{}, err
	}
	if session.ExpiresAt, err = parseTime(expires); err != nil {
		return domain.Session{}, domain.User{}, err
	}
	if session.LastSeenAt, err = parseTime(lastSeen); err != nil {
		return domain.Session{}, domain.User{}, err
	}
	if session.RevokedAt, err = nullableTime(revoked); err != nil {
		return domain.Session{}, domain.User{}, err
	}
	if user.CreatedAt, err = parseTime(userCreated); err != nil {
		return domain.Session{}, domain.User{}, err
	}
	user.Active = active == 1
	return session, user, nil
}

func (s *Store) TouchSession(ctx context.Context, id string, seenAt time.Time) error {
	result, err := s.db.ExecContext(ctx, `UPDATE sessions SET last_seen_at=? WHERE id=? AND revoked_at IS NULL`, formatTime(seenAt), id)
	if err != nil {
		return fmt.Errorf("touch session: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("touch session rows: %w", err)
	}
	if count != 1 {
		return domain.ErrUnauthenticated
	}
	return nil
}

func (s *Store) RevokeSession(ctx context.Context, id string, at time.Time) error {
	result, err := s.db.ExecContext(ctx, `UPDATE sessions SET revoked_at=? WHERE id=? AND revoked_at IS NULL`, formatTime(at), id)
	if err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("revoke session rows: %w", err)
	}
	if count == 0 {
		return domain.ErrUnauthenticated
	}
	return nil
}

func (s *Store) DeleteExpiredSessions(ctx context.Context, now time.Time) (int64, error) {
	result, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ? OR (revoked_at IS NOT NULL AND revoked_at <= ?)`, formatTime(now), formatTime(now.Add(-24*time.Hour)))
	if err != nil {
		return 0, fmt.Errorf("delete expired sessions: %w", err)
	}
	return result.RowsAffected()
}

func (s *Store) CreateSubject(ctx context.Context, id, externalRef, name string, protected bool, at time.Time) error {
	sensitivity := "standard"
	if protected {
		sensitivity = "protected"
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO subjects(id,external_ref,display_name,sensitivity,active,created_at) VALUES(?,?,?,?,1,?)`, id, externalRef, name, sensitivity, formatTime(at))
	if err != nil {
		return fmt.Errorf("create subject: %w", err)
	}
	return nil
}

func (s *Store) SubjectActive(ctx context.Context, id string) (bool, error) {
	var active int
	if err := s.db.QueryRowContext(ctx, `SELECT active FROM subjects WHERE id=?`, id).Scan(&active); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, domain.ErrNotFound
		}
		return false, fmt.Errorf("read subject: %w", err)
	}
	return active == 1, nil
}
