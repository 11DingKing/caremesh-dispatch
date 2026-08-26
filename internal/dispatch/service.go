package dispatch

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/clock"
	"github.com/11DingKing/caremesh-dispatch/internal/domain"
	"github.com/11DingKing/caremesh-dispatch/internal/execution"
	"github.com/11DingKing/caremesh-dispatch/internal/ids"
	"github.com/11DingKing/caremesh-dispatch/internal/requestctx"
	"github.com/11DingKing/caremesh-dispatch/internal/storage"
)

type Service struct {
	store     *storage.Store
	clock     clock.Clock
	execution *execution.Coordinator
}

func New(store *storage.Store, current clock.Clock, coordinator *execution.Coordinator) *Service {
	return &Service{store: store, clock: current, execution: coordinator}
}

type AssignInput struct {
	DeviceID       string `json:"device_id"`
	RequestVersion int64  `json:"request_version"`
	DeviceVersion  int64  `json:"device_version"`
}

func (s *Service) Assign(ctx context.Context, actor domain.Principal, requestID string, input AssignInput) (domain.Assignment, error) {
	if err := actor.Require("request:assign"); err != nil {
		return domain.Assignment{}, err
	}
	request, err := s.store.RequestByID(ctx, requestID)
	if err != nil {
		return domain.Assignment{}, err
	}
	assignment := domain.Assignment{ID: ids.MustNew("asn"), RequestID: requestID, DeviceID: input.DeviceID, AssignedBy: actor.UserID, WindowStart: request.WindowStart, WindowEnd: request.WindowEnd, Active: true, Version: 1, CreatedAt: s.clock.Now()}
	if request.Priority == domain.PriorityEmergency {
		if err := s.store.PreemptDevice(ctx, input.DeviceID, s.clock.Now()); err != nil {
			return domain.Assignment{}, err
		}
	}
	return s.store.AssignDevice(ctx, storage.AssignParams{Assignment: assignment, Actor: actor, RequestVersion: input.RequestVersion, DeviceVersion: input.DeviceVersion, RequestID: requestctx.RequestID(ctx), At: s.clock.Now()})
}

func (s *Service) MarkArrived(ctx context.Context, actor domain.Principal, requestID string, version int64) (domain.ServiceRequest, error) {
	if err := actor.Require("request:arrive"); err != nil {
		return domain.ServiceRequest{}, err
	}
	return s.store.TransitionRequest(ctx, storage.TransitionParams{RequestID: requestID, Actor: actor, ExpectedVersion: version, To: domain.StatusArrived, Reason: "现场值守确认设备到场", RequestIDHeader: requestctx.RequestID(ctx), At: s.clock.Now()})
}

func (s *Service) Start(ctx context.Context, actor domain.Principal, requestID string, version int64) (domain.ServiceRequest, error) {
	if err := actor.Require("request:execute"); err != nil {
		return domain.ServiceRequest{}, err
	}
	if s.execution != nil {
		if _, _, err := s.execution.Begin(requestID); err != nil {
			return domain.ServiceRequest{}, err
		}
	}
	updated, err := s.store.TransitionRequest(ctx, storage.TransitionParams{RequestID: requestID, Actor: actor, ExpectedVersion: version, To: domain.StatusExecuting, Reason: "现场确认后开始执行", RequestIDHeader: requestctx.RequestID(ctx), At: s.clock.Now()})
	if err != nil && s.execution != nil {
		s.execution.Cancel(requestID, err)
	}
	return updated, err
}

func (s *Service) Takeover(ctx context.Context, actor domain.Principal, requestID string, version int64, reason string) (domain.ServiceRequest, error) {
	if err := actor.Require("request:takeover"); err != nil {
		return domain.ServiceRequest{}, err
	}
	reason = strings.TrimSpace(reason)
	if len(reason) < 8 {
		return domain.ServiceRequest{}, &domain.FieldError{Field: "reason", Message: "takeover reason is too short"}
	}
	updated, err := s.store.TransitionRequest(ctx, storage.TransitionParams{RequestID: requestID, Actor: actor, ExpectedVersion: version, To: domain.StatusHandover, Reason: reason, RequestIDHeader: requestctx.RequestID(ctx), At: s.clock.Now()})
	if err == nil && s.execution != nil {
		s.execution.Cancel(requestID, fmt.Errorf("human takeover: %s", reason))
	}
	return updated, err
}

func (s *Service) Complete(ctx context.Context, actor domain.Principal, requestID string, version int64, summary string) (domain.ServiceRequest, error) {
	if err := actor.Require("request:execute"); err != nil {
		return domain.ServiceRequest{}, err
	}
	if len(strings.TrimSpace(summary)) < 8 {
		return domain.ServiceRequest{}, &domain.FieldError{Field: "summary", Message: "completion summary is too short"}
	}
	job := domain.Job{Kind: domain.JobNotify, AggregateID: requestID, IdempotencyKey: fmt.Sprintf("complete:%s:%d", requestID, version), Payload: `{"event":"completed"}`, Status: domain.JobPending, MaxAttempts: 5, AvailableAt: s.clock.Now(), CreatedAt: s.clock.Now(), UpdatedAt: s.clock.Now()}
	updated, err := s.store.TransitionRequest(ctx, storage.TransitionParams{RequestID: requestID, Actor: actor, ExpectedVersion: version, To: domain.StatusCompleted, Reason: summary, RequestIDHeader: requestctx.RequestID(ctx), At: s.clock.Now(), CreateJob: &job})
	if err != nil {
		return domain.ServiceRequest{}, err
	}
	if s.execution != nil {
		s.execution.Cancel(requestID, fmt.Errorf("request completed"))
	}
	return updated, nil
}

func (s *Service) ReportDevice(ctx context.Context, actor domain.Principal, id string, version int64, status domain.DeviceStatus, battery int, zone string) (domain.Device, error) {
	if err := actor.Require("device:report"); err != nil {
		return domain.Device{}, err
	}
	if battery < 0 || battery > 100 {
		return domain.Device{}, &domain.FieldError{Field: "battery_percent", Message: "must be between 0 and 100"}
	}
	if zone == "" {
		return domain.Device{}, &domain.FieldError{Field: "zone", Message: "is required"}
	}
	return s.store.UpdateDeviceReport(ctx, id, version, status, battery, zone, s.clock.Now())
}

func timeWindow(start, end time.Time) error {
	if !end.After(start) {
		return domain.ErrInvalid
	}
	return nil
}
