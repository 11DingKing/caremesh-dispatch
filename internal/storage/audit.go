package storage

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/11DingKing/caremesh-dispatch/internal/domain"
)

func (s *Store) WriteAudit(ctx context.Context, record domain.AuditRecord) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO audits(actor_id,actor_role,object_type,object_id,action,result,request_id,metadata,created_at) VALUES(?,?,?,?,?,?,?,?,?)`, record.ActorID, record.ActorRole, record.ObjectType, record.ObjectID, record.Action, record.Result, record.RequestID, record.Metadata, formatTime(record.CreatedAt))
	if err != nil {
		return fmt.Errorf("write audit: %w", err)
	}
	return nil
}

func (s *Store) ListAudits(ctx context.Context, objectType, objectID string, page domain.Page) ([]domain.AuditRecord, error) {
	page = page.Normalize()
	rows, err := s.db.QueryContext(ctx, `SELECT id,actor_id,actor_role,object_type,object_id,action,result,request_id,metadata,created_at FROM audits WHERE object_type=? AND object_id=? ORDER BY id DESC LIMIT ? OFFSET ?`, objectType, objectID, page.Limit, page.Offset)
	if err != nil {
		return nil, fmt.Errorf("list audits: %w", err)
	}
	defer rows.Close()
	results := make([]domain.AuditRecord, 0, page.Limit)
	for rows.Next() {
		var record domain.AuditRecord
		var created string
		if err := rows.Scan(&record.ID, &record.ActorID, &record.ActorRole, &record.ObjectType, &record.ObjectID, &record.Action, &record.Result, &record.RequestID, &record.Metadata, &created); err != nil {
			return nil, fmt.Errorf("scan audit: %w", err)
		}
		record.CreatedAt, err = parseTime(created)
		if err != nil {
			return nil, err
		}
		results = append(results, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate audits: %w", err)
	}
	return results, nil
}

func (s *Store) CountRows(ctx context.Context, table string) (int, error) {
	allowed := map[string]bool{"users": true, "sessions": true, "subjects": true, "authorizations": true, "service_requests": true, "devices": true, "assignments": true, "request_events": true, "background_jobs": true, "audits": true}
	if !allowed[table] {
		return 0, fmt.Errorf("unsupported table")
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&count); err != nil {
		if err == sql.ErrNoRows {
			return 0, nil
		}
		return 0, fmt.Errorf("count %s: %w", table, err)
	}
	return count, nil
}
