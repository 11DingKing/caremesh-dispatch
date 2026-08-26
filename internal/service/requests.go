package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/clock"
	"github.com/11DingKing/caremesh-dispatch/internal/domain"
	"github.com/11DingKing/caremesh-dispatch/internal/execution"
	"github.com/11DingKing/caremesh-dispatch/internal/ids"
	"github.com/11DingKing/caremesh-dispatch/internal/requestctx"
	"github.com/11DingKing/caremesh-dispatch/internal/storage"
)

type RequestService struct {
	store              *storage.Store
	clock              clock.Clock
	execution          *execution.Coordinator
	authorizationMu    sync.RWMutex
	authorizationCache map[string]cachedAuthorization
}

type cachedAuthorization struct {
	value    domain.Authorization
	loadedAt time.Time
}

func NewRequests(store *storage.Store, current clock.Clock, coordinator *execution.Coordinator) *RequestService {
	return &RequestService{store: store, clock: current, execution: coordinator, authorizationCache: make(map[string]cachedAuthorization)}
}

func (s *RequestService) authorization(ctx context.Context, id string) (domain.Authorization, error) {
	now := s.clock.Now()
	s.authorizationMu.RLock()
	cached, ok := s.authorizationCache[id]
	s.authorizationMu.RUnlock()
	if ok && now.Sub(cached.loadedAt) < 5*time.Minute {
		return cached.value, nil
	}
	authorization, err := s.store.AuthorizationByID(ctx, id)
	if err != nil {
		return domain.Authorization{}, err
	}
	s.authorizationMu.Lock()
	s.authorizationCache[id] = cachedAuthorization{value: authorization, loadedAt: now}
	s.authorizationMu.Unlock()
	return authorization, nil
}

type CreateRequestInput struct {
	SubjectID       string             `json:"subject_id"`
	AuthorizationID string             `json:"authorization_id"`
	Kind            domain.RequestKind `json:"kind"`
	Priority        domain.Priority    `json:"priority"`
	OriginZone      string             `json:"origin_zone"`
	DestinationZone string             `json:"destination_zone"`
	WindowStart     time.Time          `json:"window_start"`
	WindowEnd       time.Time          `json:"window_end"`
	Notes           string             `json:"notes"`
}

func (s *RequestService) Create(ctx context.Context, actor domain.Principal, key string, input CreateRequestInput) (domain.ServiceRequest, bool, error) {
	if err := actor.Require("request:create"); err != nil {
		return domain.ServiceRequest{}, false, err
	}
	key = strings.TrimSpace(key)
	if len(key) < 8 || len(key) > 128 {
		return domain.ServiceRequest{}, false, &domain.FieldError{Field: "Idempotency-Key", Message: "must contain 8 to 128 characters"}
	}
	now := s.clock.Now()
	active, err := s.store.SubjectActive(ctx, input.SubjectID)
	if err != nil {
		return domain.ServiceRequest{}, false, err
	}
	if !active {
		return domain.ServiceRequest{}, false, domain.ErrForbidden
	}
	authorization, err := s.authorization(ctx, input.AuthorizationID)
	if err != nil {
		return domain.ServiceRequest{}, false, err
	}
	if authorization.SubjectID != input.SubjectID {
		return domain.ServiceRequest{}, false, domain.ErrForbidden
	}
	if err := authorization.Allows(input.Kind, []string{input.OriginZone, input.DestinationZone}, input.WindowStart); err != nil {
		return domain.ServiceRequest{}, false, err
	}
	request := domain.ServiceRequest{ID: ids.MustNew("req"), SubjectID: input.SubjectID, CreatedBy: actor.UserID, AuthorizationID: input.AuthorizationID, Kind: input.Kind, Status: domain.StatusAuthorized, Priority: input.Priority, Risk: domain.RiskPending, OriginZone: input.OriginZone, DestinationZone: input.DestinationZone, WindowStart: input.WindowStart.UTC(), WindowEnd: input.WindowEnd.UTC(), Notes: strings.TrimSpace(input.Notes), Version: 1, CreatedAt: now, UpdatedAt: now}
	if err := request.Validate(now); err != nil {
		return domain.ServiceRequest{}, false, err
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return domain.ServiceRequest{}, false, fmt.Errorf("encode request hash: %w", err)
	}
	digest := sha256.Sum256(payload)
	idempotency := storage.IdempotencyRecord{ActorID: actor.UserID, Method: "POST", Path: "/v1/requests", Key: key, RequestHash: hex.EncodeToString(digest[:]), StatusCode: 201, CreatedAt: now, ExpiresAt: now.Add(24 * time.Hour)}
	created, replay, err := s.store.CreateRequest(ctx, storage.CreateRequestParams{Request: request, Actor: actor, RequestID: requestctx.RequestID(ctx), Idempotency: idempotency})
	if err != nil {
		return domain.ServiceRequest{}, false, err
	}
	return created, replay, nil
}

type RiskInput struct {
	Risk            domain.RiskLevel `json:"risk"`
	ExpectedVersion int64            `json:"expected_version"`
	Reason          string           `json:"reason"`
}

func (s *RequestService) AssessRisk(ctx context.Context, actor domain.Principal, id string, input RiskInput) (domain.ServiceRequest, error) {
	if err := actor.Require("request:risk"); err != nil {
		return domain.ServiceRequest{}, err
	}
	if input.Risk != domain.RiskLow && input.Risk != domain.RiskMedium && input.Risk != domain.RiskHigh {
		return domain.ServiceRequest{}, &domain.FieldError{Field: "risk", Message: "must be low, medium, or high"}
	}
	request, err := s.store.TransitionRequest(ctx, storage.TransitionParams{RequestID: id, Actor: actor, ExpectedVersion: input.ExpectedVersion, To: domain.StatusRiskAssessed, Risk: input.Risk, Reason: input.Reason, RequestIDHeader: requestctx.RequestID(ctx), At: s.clock.Now()})
	if err != nil {
		return domain.ServiceRequest{}, err
	}
	return request, nil
}

func (s *RequestService) Queue(ctx context.Context, actor domain.Principal, id string, expectedVersion int64) (domain.ServiceRequest, error) {
	if err := actor.Require("request:risk"); err != nil {
		return domain.ServiceRequest{}, err
	}
	return s.store.TransitionRequest(ctx, storage.TransitionParams{RequestID: id, Actor: actor, ExpectedVersion: expectedVersion, To: domain.StatusQueued, Reason: "risk accepted and request queued", RequestIDHeader: requestctx.RequestID(ctx), At: s.clock.Now()})
}

func (s *RequestService) Cancel(ctx context.Context, actor domain.Principal, id string, expectedVersion int64, reason string) (domain.ServiceRequest, error) {
	if err := actor.Require("request:cancel"); err != nil {
		return domain.ServiceRequest{}, err
	}
	current, err := s.store.RequestByID(ctx, id)
	if err != nil {
		return domain.ServiceRequest{}, err
	}
	if err := current.CanCancel(actor, s.clock.Now()); err != nil {
		return domain.ServiceRequest{}, err
	}
	job := domain.Job{Kind: domain.JobCompensate, AggregateID: id, IdempotencyKey: "cancel:" + id + fmt.Sprintf(":%d", expectedVersion), Payload: `{"reason":"request_cancelled"}`, Status: domain.JobPending, MaxAttempts: 5, AvailableAt: s.clock.Now(), CreatedAt: s.clock.Now(), UpdatedAt: s.clock.Now()}
	updated, err := s.store.TransitionRequest(ctx, storage.TransitionParams{RequestID: id, Actor: actor, ExpectedVersion: expectedVersion, To: domain.StatusCancelled, Reason: strings.TrimSpace(reason), RequestIDHeader: requestctx.RequestID(ctx), At: s.clock.Now(), CreateJob: &job})
	if err != nil {
		return domain.ServiceRequest{}, err
	}
	if s.execution != nil {
		s.execution.Cancel(id, fmt.Errorf("request cancelled: %s", reason))
	}
	return updated, nil
}

func (s *RequestService) Get(ctx context.Context, actor domain.Principal, id string) (domain.ServiceRequest, error) {
	if err := actor.Require("request:read"); err != nil {
		return domain.ServiceRequest{}, err
	}
	request, err := s.store.RequestByID(ctx, id)
	if err != nil {
		return request, err
	}
	if actor.Role != domain.RoleDispatcher && request.CreatedBy != actor.UserID {
		return domain.ServiceRequest{}, domain.ErrForbidden
	}
	return request, nil
}

func (s *RequestService) List(ctx context.Context, actor domain.Principal, filter storage.RequestFilter) ([]domain.ServiceRequest, int, error) {
	if err := actor.Require("request:read"); err != nil {
		return nil, 0, err
	}
	if actor.Role != domain.RoleDispatcher && filter.SubjectID == "" {
		return nil, 0, errors.New("non-dispatcher requests require subject filter")
	}
	return s.store.ListRequests(ctx, filter)
}
