package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/domain"
)

func (s *Store) CreateAuthorization(ctx context.Context, auth domain.Authorization) error {
	scope, err := json.Marshal(auth.Scope)
	if err != nil {
		return fmt.Errorf("encode authorization scope: %w", err)
	}
	zones, err := json.Marshal(auth.ZoneIDs)
	if err != nil {
		return fmt.Errorf("encode authorization zones: %w", err)
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO authorizations(id,subject_id,granted_by,scope_json,zones_json,valid_from,valid_until,revoked_at,reason,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		auth.ID, auth.SubjectID, auth.GrantedBy, string(scope), string(zones), formatTime(auth.ValidFrom), formatTime(auth.ValidUntil), nil, auth.Reason, formatTime(auth.CreatedAt))
	if err != nil {
		return fmt.Errorf("create authorization: %w", err)
	}
	return nil
}

func (s *Store) AuthorizationByID(ctx context.Context, id string) (domain.Authorization, error) {
	return scanAuthorization(s.db.QueryRowContext(ctx, `SELECT id,subject_id,granted_by,scope_json,zones_json,valid_from,valid_until,revoked_at,reason,created_at FROM authorizations WHERE id=?`, id))
}

func scanAuthorization(row *sql.Row) (domain.Authorization, error) {
	var auth domain.Authorization
	var scope, zones, validFrom, validUntil, created string
	var revoked sql.NullString
	if err := row.Scan(&auth.ID, &auth.SubjectID, &auth.GrantedBy, &scope, &zones, &validFrom, &validUntil, &revoked, &auth.Reason, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return auth, domain.ErrNotFound
		}
		return auth, fmt.Errorf("scan authorization: %w", err)
	}
	if err := json.Unmarshal([]byte(scope), &auth.Scope); err != nil {
		return auth, fmt.Errorf("decode authorization scope: %w", err)
	}
	if err := json.Unmarshal([]byte(zones), &auth.ZoneIDs); err != nil {
		return auth, fmt.Errorf("decode authorization zones: %w", err)
	}
	var err error
	if auth.ValidFrom, err = parseTime(validFrom); err != nil {
		return auth, err
	}
	if auth.ValidUntil, err = parseTime(validUntil); err != nil {
		return auth, err
	}
	if auth.CreatedAt, err = parseTime(created); err != nil {
		return auth, err
	}
	if auth.RevokedAt, err = nullableTime(revoked); err != nil {
		return auth, err
	}
	return auth, nil
}

func (s *Store) RevokeAuthorization(ctx context.Context, id string, at time.Time) error {
	result, err := s.db.ExecContext(ctx, `UPDATE authorizations SET revoked_at=? WHERE id=? AND revoked_at IS NULL`, formatTime(at), id)
	if err != nil {
		return fmt.Errorf("revoke authorization: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("revoke authorization rows: %w", err)
	}
	if count == 0 {
		return domain.ErrNotFound
	}
	return nil
}
