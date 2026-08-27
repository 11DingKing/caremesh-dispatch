package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/domain"
)

func insertJob(ctx context.Context, q querier, job domain.Job) error {
	_, err := q.ExecContext(ctx, `INSERT INTO background_jobs(kind,aggregate_id,idempotency_key,payload,status,attempts,max_attempts,available_at,lease_owner,lease_until,last_error,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(idempotency_key) DO NOTHING`,
		job.Kind, job.AggregateID, job.IdempotencyKey, job.Payload, job.Status, job.Attempts, job.MaxAttempts, formatTime(job.AvailableAt), job.LeaseOwner, nil, job.LastError, formatTime(job.CreatedAt), formatTime(job.UpdatedAt))
	if err != nil {
		return fmt.Errorf("insert background job: %w", err)
	}
	return nil
}

func (s *Store) EnqueueJob(ctx context.Context, job domain.Job) error {
	return insertJob(ctx, s.db, job)
}

func (s *Store) ClaimJob(ctx context.Context, owner string, now time.Time, lease time.Duration) (domain.Job, error) {
	var claimed domain.Job
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx, `SELECT id,kind,aggregate_id,idempotency_key,payload,status,attempts,max_attempts,available_at,lease_owner,lease_until,last_error,created_at,updated_at FROM background_jobs
        WHERE (status='pending' OR (status='leased' AND lease_until <= ?)) AND available_at <= ? ORDER BY available_at,id LIMIT 1`, formatTime(now), formatTime(now))
		job, err := scanJob(row)
		if err != nil {
			return err
		}
		until := now.Add(lease)
		result, err := tx.ExecContext(ctx, `UPDATE background_jobs SET status='leased',lease_owner=?,lease_until=?,attempts=attempts+1,updated_at=? WHERE id=? AND (status='pending' OR lease_until <= ?)`, owner, formatTime(until), formatTime(now), job.ID, formatTime(now))
		if err != nil {
			return fmt.Errorf("claim job: %w", err)
		}
		if count, _ := result.RowsAffected(); count != 1 {
			return domain.ErrConflict
		}
		claimed, err = jobByID(ctx, tx, job.ID)
		return err
	})
	return claimed, err
}

func scanJob(row *sql.Row) (domain.Job, error) {
	var job domain.Job
	var available, created, updated string
	var leaseUntil sql.NullString
	err := row.Scan(&job.ID, &job.Kind, &job.AggregateID, &job.IdempotencyKey, &job.Payload, &job.Status, &job.Attempts, &job.MaxAttempts, &available, &job.LeaseOwner, &leaseUntil, &job.LastError, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return job, domain.ErrNotFound
	}
	if err != nil {
		return job, fmt.Errorf("scan job: %w", err)
	}
	if job.AvailableAt, err = parseTime(available); err != nil {
		return job, err
	}
	if job.CreatedAt, err = parseTime(created); err != nil {
		return job, err
	}
	if job.UpdatedAt, err = parseTime(updated); err != nil {
		return job, err
	}
	if job.LeaseUntil, err = nullableTime(leaseUntil); err != nil {
		return job, err
	}
	return job, nil
}

func jobByID(ctx context.Context, q querier, id int64) (domain.Job, error) {
	return scanJob(q.QueryRowContext(ctx, `SELECT id,kind,aggregate_id,idempotency_key,payload,status,attempts,max_attempts,available_at,lease_owner,lease_until,last_error,created_at,updated_at FROM background_jobs WHERE id=?`, id))
}

func (s *Store) CompleteJob(ctx context.Context, id int64, owner string, at time.Time) error {
	result, err := s.db.ExecContext(ctx, `UPDATE background_jobs SET status='succeeded',lease_owner='',lease_until=NULL,last_error='',updated_at=? WHERE id=? AND status='leased' AND lease_owner=?`, formatTime(at), id, owner)
	if err != nil {
		return fmt.Errorf("complete job: %w", err)
	}
	if count, _ := result.RowsAffected(); count != 1 {
		return domain.ErrConflict
	}
	return nil
}

func (s *Store) FailJob(ctx context.Context, id int64, owner, message string, at time.Time) (domain.Job, error) {
	job, err := jobByID(ctx, s.db, id)
	if err != nil {
		return job, err
	}
	status := domain.JobPending
	available := at.Add(job.RetryDelay())
	if job.Exhausted() {
		status = domain.JobDead
		available = at
	}
	result, err := s.db.ExecContext(ctx, `UPDATE background_jobs SET status=?,available_at=?,lease_owner='',lease_until=NULL,last_error=?,updated_at=? WHERE id=? AND status='leased' AND lease_owner=?`, status, formatTime(available), message, formatTime(at), id, owner)
	if err != nil {
		return job, fmt.Errorf("fail job: %w", err)
	}
	if count, _ := result.RowsAffected(); count != 1 {
		return job, domain.ErrConflict
	}
	return jobByID(ctx, s.db, id)
}

func (s *Store) RecoverLeases(ctx context.Context, now time.Time) (int64, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE background_jobs SET status='pending',lease_owner='',lease_until=NULL,updated_at=? WHERE status='leased' AND lease_until <= ?`, formatTime(now), formatTime(now))
	if err != nil {
		return 0, fmt.Errorf("recover leases: %w", err)
	}
	return result.RowsAffected()
}

func (s *Store) RecoverOwnerLeases(ctx context.Context, owner string, now time.Time) (int64, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE background_jobs SET status='pending',lease_owner='',lease_until=NULL,updated_at=? WHERE status='leased' AND lease_owner=?`, formatTime(now), owner)
	if err != nil {
		return 0, fmt.Errorf("recover owner leases: %w", err)
	}
	return result.RowsAffected()
}
