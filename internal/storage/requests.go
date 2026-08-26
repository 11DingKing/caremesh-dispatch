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

type IdempotencyRecord struct {
	ActorID     string
	Method      string
	Path        string
	Key         string
	RequestHash string
	ResourceID  string
	StatusCode  int
	CreatedAt   time.Time
	ExpiresAt   time.Time
}

func (s *Store) FindIdempotency(ctx context.Context, actor, method, path, key string) (IdempotencyRecord, error) {
	return findIdempotency(ctx, s.db, actor, method, path, key)
}

func findIdempotency(ctx context.Context, q querier, actor, method, path, key string) (IdempotencyRecord, error) {
	var record IdempotencyRecord
	var created, expires string
	err := q.QueryRowContext(ctx, `SELECT actor_id,http_method,path,key,request_hash,resource_id,response_code,created_at,expires_at FROM idempotency_keys WHERE actor_id=? AND http_method=? AND path=? AND key=?`, actor, method, path, key).
		Scan(&record.ActorID, &record.Method, &record.Path, &record.Key, &record.RequestHash, &record.ResourceID, &record.StatusCode, &created, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return record, domain.ErrNotFound
	}
	if err != nil {
		return record, fmt.Errorf("read idempotency key: %w", err)
	}
	if record.CreatedAt, err = parseTime(created); err != nil {
		return record, err
	}
	if record.ExpiresAt, err = parseTime(expires); err != nil {
		return record, err
	}
	return record, nil
}

type CreateRequestParams struct {
	Request     domain.ServiceRequest
	Actor       domain.Principal
	RequestID   string
	Idempotency IdempotencyRecord
}

func (s *Store) CreateRequest(ctx context.Context, params CreateRequestParams) (domain.ServiceRequest, bool, error) {
	var created domain.ServiceRequest
	var replay bool
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		existing, err := findIdempotency(ctx, tx, params.Idempotency.ActorID, params.Idempotency.Method, params.Idempotency.Path, params.Idempotency.Key)
		if err == nil {
			if existing.RequestHash != params.Idempotency.RequestHash {
				return &domain.ConflictError{Resource: "idempotency_key", Reason: "key was used for a different request"}
			}
			created, err = requestByID(ctx, tx, existing.ResourceID)
			replay = true
			return err
		}
		if !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		r := params.Request
		_, err = tx.ExecContext(ctx, `INSERT INTO service_requests(id,subject_id,created_by,authorization_id,kind,status,priority,risk,origin_zone,destination_zone,window_start,window_end,notes,version,created_at,updated_at,cancelled_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,NULL)`,
			r.ID, r.SubjectID, r.CreatedBy, r.AuthorizationID, r.Kind, r.Status, r.Priority, r.Risk, r.OriginZone, r.DestinationZone, formatTime(r.WindowStart), formatTime(r.WindowEnd), r.Notes, r.Version, formatTime(r.CreatedAt), formatTime(r.UpdatedAt))
		if err != nil {
			return fmt.Errorf("insert service request: %w", err)
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO request_events(request_id,actor_id,from_status,to_status,reason,request_id_header,created_at) VALUES(?,?,?,?,?,?,?)`,
			r.ID, params.Actor.UserID, "", r.Status, "request created with valid authorization", params.RequestID, formatTime(r.CreatedAt))
		if err != nil {
			return fmt.Errorf("insert initial request event: %w", err)
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO audits(actor_id,actor_role,object_type,object_id,action,result,request_id,metadata,created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
			params.Actor.UserID, params.Actor.Role, "service_request", r.ID, "request.create", "success", params.RequestID, `{}`, formatTime(r.CreatedAt))
		if err != nil {
			return fmt.Errorf("insert request audit: %w", err)
		}
		idempotency := params.Idempotency
		_, err = tx.ExecContext(ctx, `INSERT INTO idempotency_keys(actor_id,http_method,path,key,request_hash,resource_id,response_code,created_at,expires_at) VALUES(?,?,?,?,?,?,?,?,?)`,
			idempotency.ActorID, idempotency.Method, idempotency.Path, idempotency.Key, idempotency.RequestHash, r.ID, idempotency.StatusCode, formatTime(idempotency.CreatedAt), formatTime(idempotency.ExpiresAt))
		if err != nil {
			return fmt.Errorf("insert idempotency key: %w", err)
		}
		created = r
		return nil
	})
	return created, replay, err
}

func (s *Store) RequestByID(ctx context.Context, id string) (domain.ServiceRequest, error) {
	return requestByID(ctx, s.db, id)
}

func requestByID(ctx context.Context, q querier, id string) (domain.ServiceRequest, error) {
	row := q.QueryRowContext(ctx, `SELECT id,subject_id,created_by,authorization_id,kind,status,priority,risk,origin_zone,destination_zone,window_start,window_end,notes,version,created_at,updated_at,cancelled_at FROM service_requests WHERE id=?`, id)
	return scanRequest(row)
}

func scanRequest(row *sql.Row) (domain.ServiceRequest, error) {
	var request domain.ServiceRequest
	var windowStart, windowEnd, created, updated string
	var cancelled sql.NullString
	err := row.Scan(&request.ID, &request.SubjectID, &request.CreatedBy, &request.AuthorizationID, &request.Kind, &request.Status, &request.Priority, &request.Risk, &request.OriginZone, &request.DestinationZone, &windowStart, &windowEnd, &request.Notes, &request.Version, &created, &updated, &cancelled)
	if errors.Is(err, sql.ErrNoRows) {
		return request, domain.ErrNotFound
	}
	if err != nil {
		return request, fmt.Errorf("scan service request: %w", err)
	}
	if request.WindowStart, err = parseTime(windowStart); err != nil {
		return request, err
	}
	if request.WindowEnd, err = parseTime(windowEnd); err != nil {
		return request, err
	}
	if request.CreatedAt, err = parseTime(created); err != nil {
		return request, err
	}
	if request.UpdatedAt, err = parseTime(updated); err != nil {
		return request, err
	}
	if request.CancelledAt, err = nullableTime(cancelled); err != nil {
		return request, err
	}
	return request, nil
}

type TransitionParams struct {
	RequestID       string
	Actor           domain.Principal
	ExpectedVersion int64
	To              domain.RequestStatus
	Risk            domain.RiskLevel
	Reason          string
	RequestIDHeader string
	At              time.Time
	CreateJob       *domain.Job
}

func (s *Store) TransitionRequest(ctx context.Context, params TransitionParams) (domain.ServiceRequest, error) {
	var updated domain.ServiceRequest
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		current, err := requestByID(ctx, tx, params.RequestID)
		if err != nil {
			return err
		}
		if current.Version != params.ExpectedVersion {
			return domain.ErrVersion
		}
		if err := domain.ValidateTransition(current.Status, params.To); err != nil {
			return err
		}
		risk := current.Risk
		if params.Risk != "" {
			risk = params.Risk
		}
		var cancelled any
		if params.To == domain.StatusCancelled {
			cancelled = formatTime(params.At)
		}
		result, err := tx.ExecContext(ctx, `UPDATE service_requests SET status=?,risk=?,version=version+1,updated_at=?,cancelled_at=COALESCE(?,cancelled_at) WHERE id=? AND version=?`,
			params.To, risk, formatTime(params.At), cancelled, current.ID, current.Version)
		if err != nil {
			return fmt.Errorf("transition request: %w", err)
		}
		count, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("transition rows: %w", err)
		}
		if count != 1 {
			return domain.ErrVersion
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO request_events(request_id,actor_id,from_status,to_status,reason,request_id_header,created_at) VALUES(?,?,?,?,?,?,?)`, current.ID, params.Actor.UserID, current.Status, params.To, params.Reason, params.RequestIDHeader, formatTime(params.At))
		if err != nil {
			return fmt.Errorf("insert transition event: %w", err)
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO audits(actor_id,actor_role,object_type,object_id,action,result,request_id,metadata,created_at) VALUES(?,?,?,?,?,?,?,?,?)`, params.Actor.UserID, params.Actor.Role, "service_request", current.ID, "request.transition", "success", params.RequestIDHeader, fmt.Sprintf(`{"from":%q,"to":%q}`, current.Status, params.To), formatTime(params.At))
		if err != nil {
			return fmt.Errorf("insert transition audit: %w", err)
		}
		if params.CreateJob != nil {
			if err := insertJob(ctx, tx, *params.CreateJob); err != nil {
				return err
			}
		}
		if params.To == domain.StatusCancelled || params.To == domain.StatusCompleted {
			if err := releaseAssignmentTx(ctx, tx, current.ID, params.At); err != nil {
				return err
			}
		}
		updated, err = requestByID(ctx, tx, current.ID)
		return err
	})
	return updated, err
}

func (s *Store) CompleteRequest(ctx context.Context, params TransitionParams, notification domain.Job) (domain.ServiceRequest, error) {
	// Fold the notification job into the transition transaction via CreateJob so
	// the completion status, device release, and notification enqueue commit or
	// roll back together. TransitionRequest already inserts CreateJob and releases
	// the assignment inside the same transaction, avoiding a partial state where
	// the request is marked completed and the device released but no notification
	// is enqueued when the job write fails.
	params.CreateJob = &notification
	return s.TransitionRequest(ctx, params)
}

type RequestFilter struct {
	Statuses  []domain.RequestStatus
	SubjectID string
	Kind      domain.RequestKind
	Page      domain.Page
}

func (s *Store) ListRequests(ctx context.Context, filter RequestFilter) ([]domain.ServiceRequest, int, error) {
	page := filter.Page.Normalize()
	where := []string{"1=1"}
	args := make([]any, 0)
	if filter.SubjectID != "" {
		where = append(where, "subject_id=?")
		args = append(args, filter.SubjectID)
	}
	if filter.Kind != "" {
		where = append(where, "kind=?")
		args = append(args, filter.Kind)
	}
	if len(filter.Statuses) > 0 {
		placeholders := make([]string, len(filter.Statuses))
		for index, status := range filter.Statuses {
			placeholders[index] = "?"
			args = append(args, status)
		}
		where = append(where, "status IN ("+strings.Join(placeholders, ",")+")")
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM service_requests WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count requests: %w", err)
	}
	orderColumn := "created_at"
	if page.Sort == "priority" {
		orderColumn = "priority"
	}
	query := `SELECT id,subject_id,created_by,authorization_id,kind,status,priority,risk,origin_zone,destination_zone,window_start,window_end,notes,version,created_at,updated_at,cancelled_at FROM service_requests WHERE ` + clause + ` ORDER BY ` + orderColumn + ` ` + strings.ToUpper(page.Order) + `, id ASC LIMIT ? OFFSET ?`
	rows, err := s.db.QueryContext(ctx, query, append(args, page.Limit, page.Offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("list requests: %w", err)
	}
	defer rows.Close()
	results := make([]domain.ServiceRequest, 0, page.Limit)
	for rows.Next() {
		var request domain.ServiceRequest
		var start, end, created, updated string
		var cancelled sql.NullString
		if err := rows.Scan(&request.ID, &request.SubjectID, &request.CreatedBy, &request.AuthorizationID, &request.Kind, &request.Status, &request.Priority, &request.Risk, &request.OriginZone, &request.DestinationZone, &start, &end, &request.Notes, &request.Version, &created, &updated, &cancelled); err != nil {
			return nil, 0, fmt.Errorf("scan request list: %w", err)
		}
		request.WindowStart, err = parseTime(start)
		if err != nil {
			return nil, 0, err
		}
		request.WindowEnd, err = parseTime(end)
		if err != nil {
			return nil, 0, err
		}
		request.CreatedAt, err = parseTime(created)
		if err != nil {
			return nil, 0, err
		}
		request.UpdatedAt, err = parseTime(updated)
		if err != nil {
			return nil, 0, err
		}
		request.CancelledAt, err = nullableTime(cancelled)
		if err != nil {
			return nil, 0, err
		}
		results = append(results, request)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate requests: %w", err)
	}
	return results, total, nil
}
