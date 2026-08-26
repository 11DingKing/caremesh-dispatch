package domain

import (
	"fmt"
	"strings"
	"time"
)

type RequestKind string

const (
	KindCompanion  RequestKind = "companion"
	KindGuidance   RequestKind = "guidance"
	KindDelivery   RequestKind = "delivery"
	KindInspection RequestKind = "inspection"
)

func (k RequestKind) Valid() bool {
	switch k {
	case KindCompanion, KindGuidance, KindDelivery, KindInspection:
		return true
	default:
		return false
	}
}

type Priority int

const (
	PriorityRoutine   Priority = 10
	PriorityImportant Priority = 50
	PriorityEmergency Priority = 100
)

func (p Priority) Valid() bool {
	return p == PriorityRoutine || p == PriorityImportant || p == PriorityEmergency
}

type RiskLevel string

const (
	RiskPending RiskLevel = "pending"
	RiskLow     RiskLevel = "low"
	RiskMedium  RiskLevel = "medium"
	RiskHigh    RiskLevel = "high"
)

type RequestStatus string

const (
	StatusAuthorized   RequestStatus = "authorized"
	StatusRiskAssessed RequestStatus = "risk_assessed"
	StatusQueued       RequestStatus = "queued"
	StatusAssigned     RequestStatus = "assigned"
	StatusArrived      RequestStatus = "arrived"
	StatusExecuting    RequestStatus = "executing"
	StatusHandover     RequestStatus = "handover"
	StatusCompleted    RequestStatus = "completed"
	StatusReviewed     RequestStatus = "reviewed"
	StatusCancelled    RequestStatus = "cancelled"
	StatusArchived     RequestStatus = "archived"
)

var requestTransitions = map[RequestStatus]map[RequestStatus]bool{
	StatusAuthorized:   {StatusRiskAssessed: true, StatusCancelled: true},
	StatusRiskAssessed: {StatusQueued: true, StatusCancelled: true},
	StatusQueued:       {StatusAssigned: true, StatusCancelled: true},
	StatusAssigned:     {StatusArrived: true, StatusQueued: true, StatusCancelled: true},
	StatusArrived:      {StatusExecuting: true, StatusHandover: true, StatusCancelled: true},
	StatusExecuting:    {StatusHandover: true, StatusCompleted: true, StatusCancelled: true},
	StatusHandover:     {StatusCompleted: true, StatusCancelled: true},
	StatusCompleted:    {StatusReviewed: true},
	StatusReviewed:     {StatusArchived: true},
	StatusCancelled:    {StatusArchived: true},
}

func (s RequestStatus) Terminal() bool {
	return s == StatusArchived
}

func (s RequestStatus) Active() bool {
	switch s {
	case StatusAuthorized, StatusRiskAssessed, StatusQueued, StatusAssigned, StatusArrived, StatusExecuting, StatusHandover:
		return true
	default:
		return false
	}
}

func ValidateTransition(from, to RequestStatus) error {
	if from.Terminal() {
		return fmt.Errorf("%w: request already archived", ErrTerminal)
	}
	if !requestTransitions[from][to] {
		return fmt.Errorf("%w: request cannot move from %s to %s", ErrConflict, from, to)
	}
	return nil
}

type ServiceRequest struct {
	ID              string        `json:"id"`
	SubjectID       string        `json:"subject_id"`
	CreatedBy       string        `json:"created_by"`
	AuthorizationID string        `json:"authorization_id"`
	Kind            RequestKind   `json:"kind"`
	Status          RequestStatus `json:"status"`
	Priority        Priority      `json:"priority"`
	Risk            RiskLevel     `json:"risk"`
	OriginZone      string        `json:"origin_zone"`
	DestinationZone string        `json:"destination_zone"`
	WindowStart     time.Time     `json:"window_start"`
	WindowEnd       time.Time     `json:"window_end"`
	Notes           string        `json:"notes,omitempty"`
	Version         int64         `json:"version"`
	CreatedAt       time.Time     `json:"created_at"`
	UpdatedAt       time.Time     `json:"updated_at"`
	CancelledAt     *time.Time    `json:"cancelled_at,omitempty"`
}

func (r ServiceRequest) Validate(now time.Time) error {
	if err := Require(strings.TrimSpace(r.SubjectID), "subject_id"); err != nil {
		return err
	}
	if err := Require(strings.TrimSpace(r.AuthorizationID), "authorization_id"); err != nil {
		return err
	}
	if !r.Kind.Valid() {
		return &FieldError{Field: "kind", Message: "unsupported service kind"}
	}
	if !r.Priority.Valid() {
		return &FieldError{Field: "priority", Message: "unsupported priority"}
	}
	if !r.WindowEnd.After(r.WindowStart) {
		return &FieldError{Field: "window_end", Message: "must be after window_start"}
	}
	if r.WindowEnd.Sub(r.WindowStart) > 24*time.Hour {
		return &FieldError{Field: "window_end", Message: "service window cannot exceed 24 hours"}
	}
	if r.WindowEnd.Before(now) {
		return &FieldError{Field: "window_end", Message: "service window already ended"}
	}
	if len(r.Notes) > 1000 {
		return &FieldError{Field: "notes", Message: "cannot exceed 1000 characters"}
	}
	return nil
}

func (r ServiceRequest) CanCancel(actor Principal, now time.Time) error {
	if !r.Status.Active() {
		return fmt.Errorf("%w: status %s cannot be cancelled", ErrConflict, r.Status)
	}
	if actor.Role == RoleDispatcher {
		return nil
	}
	if actor.UserID != r.CreatedBy {
		return ErrForbidden
	}
	if r.Status == StatusExecuting || r.Status == StatusHandover {
		return fmt.Errorf("%w: active work requires dispatcher cancellation", ErrForbidden)
	}
	if now.After(r.WindowEnd) {
		return ErrExpired
	}
	return nil
}
