package domain

import (
	"errors"
	"testing"
	"time"
)

func TestRequestKindValidation(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		kind  RequestKind
		valid bool
	}{
		{"companion", KindCompanion, true}, {"guidance", KindGuidance, true}, {"delivery", KindDelivery, true}, {"inspection", KindInspection, true}, {"empty", "", false}, {"unknown", "cleaning", false},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.kind.Valid(); got != tc.valid {
				t.Fatalf("Valid()=%v want %v", got, tc.valid)
			}
		})
	}
}

func TestPriorityValidation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		priority Priority
		valid    bool
	}{{PriorityRoutine, true}, {PriorityImportant, true}, {PriorityEmergency, true}, {0, false}, {20, false}, {101, false}} {
		if got := tc.priority.Valid(); got != tc.valid {
			t.Errorf("priority %d validity=%v want %v", tc.priority, got, tc.valid)
		}
	}
}

func TestAllowedRequestTransitions(t *testing.T) {
	t.Parallel()
	paths := [][]RequestStatus{
		{StatusAuthorized, StatusRiskAssessed, StatusQueued, StatusAssigned, StatusArrived, StatusExecuting, StatusCompleted, StatusReviewed, StatusArchived},
		{StatusAuthorized, StatusCancelled, StatusArchived},
		{StatusAssigned, StatusQueued, StatusCancelled, StatusArchived},
		{StatusArrived, StatusHandover, StatusCompleted, StatusReviewed, StatusArchived},
	}
	for index, path := range paths {
		for step := 1; step < len(path); step++ {
			if err := ValidateTransition(path[step-1], path[step]); err != nil {
				t.Errorf("path %d step %s -> %s: %v", index, path[step-1], path[step], err)
			}
		}
	}
}

func TestIllegalRequestTransitions(t *testing.T) {
	t.Parallel()
	cases := []struct {
		from, to RequestStatus
		target   error
	}{
		{StatusAuthorized, StatusAssigned, ErrConflict}, {StatusRiskAssessed, StatusCompleted, ErrConflict}, {StatusQueued, StatusExecuting, ErrConflict}, {StatusCompleted, StatusCancelled, ErrConflict}, {StatusArchived, StatusAuthorized, ErrTerminal}, {StatusArchived, StatusCancelled, ErrTerminal},
	}
	for _, tc := range cases {
		err := ValidateTransition(tc.from, tc.to)
		if !errors.Is(err, tc.target) {
			t.Errorf("%s -> %s error=%v want %v", tc.from, tc.to, err, tc.target)
		}
	}
}

func TestRequestStatusProperties(t *testing.T) {
	t.Parallel()
	cases := []struct {
		status           RequestStatus
		active, terminal bool
	}{
		{StatusAuthorized, true, false}, {StatusRiskAssessed, true, false}, {StatusQueued, true, false}, {StatusAssigned, true, false}, {StatusArrived, true, false}, {StatusExecuting, true, false}, {StatusHandover, true, false}, {StatusCompleted, false, false}, {StatusReviewed, false, false}, {StatusCancelled, false, false}, {StatusArchived, false, true},
	}
	for _, tc := range cases {
		if got := tc.status.Active(); got != tc.active {
			t.Errorf("%s Active=%v", tc.status, got)
		}
		if got := tc.status.Terminal(); got != tc.terminal {
			t.Errorf("%s Terminal=%v", tc.status, got)
		}
	}
}

func validRequest(now time.Time) ServiceRequest {
	return ServiceRequest{ID: "req_1", SubjectID: "sub_1", CreatedBy: "usr_1", AuthorizationID: "auth_1", Kind: KindGuidance, Status: StatusAuthorized, Priority: PriorityRoutine, Risk: RiskPending, OriginZone: "zone_a", DestinationZone: "zone_b", WindowStart: now.Add(time.Hour), WindowEnd: now.Add(2 * time.Hour), Version: 1, CreatedAt: now, UpdatedAt: now}
}

func TestServiceRequestValidation(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 26, 8, 0, 0, 0, time.UTC)
	if err := validRequest(now).Validate(now); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(*ServiceRequest)
		field  string
	}{
		{"subject missing", func(r *ServiceRequest) { r.SubjectID = "" }, "subject_id"},
		{"authorization missing", func(r *ServiceRequest) { r.AuthorizationID = "" }, "authorization_id"},
		{"kind unsupported", func(r *ServiceRequest) { r.Kind = "teleport" }, "kind"},
		{"priority unsupported", func(r *ServiceRequest) { r.Priority = 23 }, "priority"},
		{"end before start", func(r *ServiceRequest) { r.WindowEnd = r.WindowStart }, "window_end"},
		{"window too long", func(r *ServiceRequest) { r.WindowEnd = r.WindowStart.Add(25 * time.Hour) }, "window_end"},
		{"already ended", func(r *ServiceRequest) { r.WindowStart = now.Add(-2 * time.Hour); r.WindowEnd = now.Add(-time.Hour) }, "window_end"},
		{"notes too long", func(r *ServiceRequest) { r.Notes = string(make([]byte, 1001)) }, "notes"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			request := validRequest(now)
			tc.mutate(&request)
			err := request.Validate(now)
			var fieldErr *FieldError
			if !errors.As(err, &fieldErr) {
				t.Fatalf("error=%v want FieldError", err)
			}
			if fieldErr.Field != tc.field {
				t.Fatalf("field=%s want %s", fieldErr.Field, tc.field)
			}
		})
	}
}

func TestRequestCancellationRules(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 26, 8, 0, 0, 0, time.UTC)
	creator := Principal{UserID: "usr_1", Role: RoleGuardian}
	dispatcher := Principal{UserID: "usr_2", Role: RoleDispatcher}
	other := Principal{UserID: "usr_3", Role: RoleCaregiver}
	request := validRequest(now)
	if err := request.CanCancel(creator, now); err != nil {
		t.Fatalf("creator cannot cancel: %v", err)
	}
	if err := request.CanCancel(dispatcher, now); err != nil {
		t.Fatalf("dispatcher cannot cancel: %v", err)
	}
	if err := request.CanCancel(other, now); !errors.Is(err, ErrForbidden) {
		t.Fatalf("other error=%v", err)
	}
	request.Status = StatusExecuting
	if err := request.CanCancel(creator, now); !errors.Is(err, ErrForbidden) {
		t.Fatalf("executing creator error=%v", err)
	}
	if err := request.CanCancel(dispatcher, now); err != nil {
		t.Fatalf("dispatcher should cancel executing request: %v", err)
	}
	request.Status = StatusCompleted
	if err := request.CanCancel(dispatcher, now); !errors.Is(err, ErrConflict) {
		t.Fatalf("completed error=%v", err)
	}
	request.Status = StatusQueued
	request.WindowEnd = now.Add(-time.Minute)
	if err := request.CanCancel(creator, now); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired error=%v", err)
	}
}

func TestRequireAndTypedErrors(t *testing.T) {
	t.Parallel()
	if err := Require("value", "field"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	err := Require("", "subject")
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("Require error=%v", err)
	}
	var fieldErr *FieldError
	if !errors.As(err, &fieldErr) || fieldErr.Field != "subject" {
		t.Fatalf("unexpected field error %#v", fieldErr)
	}
	conflict := &ConflictError{Resource: "dev_1", Reason: "overlap"}
	if !errors.Is(conflict, ErrConflict) {
		t.Fatal("conflict does not unwrap")
	}
	if conflict.Error() != "dev_1 conflict: overlap" {
		t.Fatalf("message=%q", conflict.Error())
	}
}
