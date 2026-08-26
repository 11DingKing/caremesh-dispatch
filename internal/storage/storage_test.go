package storage

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/domain"
)

type fixture struct {
	store      *Store
	path       string
	now        time.Time
	dispatcher domain.Principal
	guardian   domain.Principal
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "caremesh.db")
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Date(2026, 8, 26, 8, 0, 0, 0, time.UTC)
	users := []domain.User{{ID: "usr_guardian", Email: "guardian@test", PasswordHash: "hash", Role: domain.RoleGuardian, DisplayName: "Guardian", Active: true, CreatedAt: now}, {ID: "usr_dispatcher", Email: "dispatcher@test", PasswordHash: "hash", Role: domain.RoleDispatcher, DisplayName: "Dispatcher", Active: true, CreatedAt: now}, {ID: "usr_attendant", Email: "attendant@test", PasswordHash: "hash", Role: domain.RoleAttendant, DisplayName: "Attendant", Active: true, CreatedAt: now}}
	for _, user := range users {
		if err := store.CreateUser(ctx, user); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.CreateSubject(ctx, "sub_1", "external-1", "Subject", true, now); err != nil {
		t.Fatal(err)
	}
	for _, zone := range []domain.RestrictedZone{{ID: "zone_a", Name: "A", MinimumRiskLevel: domain.RiskLow, Active: true}, {ID: "zone_b", Name: "B", MinimumRiskLevel: domain.RiskMedium, Active: true}} {
		if err := store.CreateZone(ctx, zone); err != nil {
			t.Fatal(err)
		}
	}
	auth := domain.Authorization{ID: "auth_1", SubjectID: "sub_1", GrantedBy: "usr_guardian", Scope: []domain.RequestKind{domain.KindGuidance, domain.KindDelivery}, ZoneIDs: []string{"zone_a", "zone_b"}, ValidFrom: now.Add(-time.Hour), ValidUntil: now.Add(24 * time.Hour), Reason: "test", CreatedAt: now}
	if err := store.CreateAuthorization(ctx, auth); err != nil {
		t.Fatal(err)
	}
	device := domain.Device{ID: "dev_1", Label: "Device 1", Capabilities: []string{"guidance", "delivery"}, Status: domain.DeviceOnline, BatteryPercent: 90, CurrentZone: "zone_a", Version: 1, LastSeenAt: now, UpdatedAt: now}
	if err := store.CreateDevice(ctx, device); err != nil {
		t.Fatal(err)
	}
	return fixture{store: store, path: path, now: now, guardian: domain.Principal{UserID: "usr_guardian", Role: domain.RoleGuardian}, dispatcher: domain.Principal{UserID: "usr_dispatcher", Role: domain.RoleDispatcher}}
}

func (f fixture) createRequest(t *testing.T, id string, start time.Time) domain.ServiceRequest {
	t.Helper()
	request := domain.ServiceRequest{ID: id, SubjectID: "sub_1", CreatedBy: f.guardian.UserID, AuthorizationID: "auth_1", Kind: domain.KindGuidance, Status: domain.StatusAuthorized, Priority: domain.PriorityRoutine, Risk: domain.RiskPending, OriginZone: "zone_a", DestinationZone: "zone_b", WindowStart: start, WindowEnd: start.Add(time.Hour), Version: 1, CreatedAt: f.now, UpdatedAt: f.now}
	idempotency := IdempotencyRecord{ActorID: f.guardian.UserID, Method: "POST", Path: "/v1/requests", Key: "key-" + id, RequestHash: "hash-" + id, StatusCode: 201, CreatedAt: f.now, ExpiresAt: f.now.Add(time.Hour)}
	created, replay, err := f.store.CreateRequest(context.Background(), CreateRequestParams{Request: request, Actor: f.guardian, RequestID: "http-req-1", Idempotency: idempotency})
	if err != nil {
		t.Fatal(err)
	}
	if replay {
		t.Fatal("first create replayed")
	}
	return created
}

func (f fixture) queueRequest(t *testing.T, id string, start time.Time) domain.ServiceRequest {
	t.Helper()
	request := f.createRequest(t, id, start)
	updated, err := f.store.TransitionRequest(context.Background(), TransitionParams{RequestID: id, Actor: f.dispatcher, ExpectedVersion: request.Version, To: domain.StatusRiskAssessed, Risk: domain.RiskLow, Reason: "assessed", RequestIDHeader: "http-1", At: f.now})
	if err != nil {
		t.Fatal(err)
	}
	queued, err := f.store.TransitionRequest(context.Background(), TransitionParams{RequestID: id, Actor: f.dispatcher, ExpectedVersion: updated.Version, To: domain.StatusQueued, Reason: "queued", RequestIDHeader: "http-2", At: f.now})
	if err != nil {
		t.Fatal(err)
	}
	return queued
}

func TestMigrationsAreRepeatableAndReady(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.store.Ready(ctx); err != nil {
		t.Fatalf("ready: %v", err)
	}
	if err := f.store.Migrate(ctx); err != nil {
		t.Fatalf("repeat migration: %v", err)
	}
	var count int
	if err := f.store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Fatalf("migration count=%d", count)
	}
	for _, table := range []string{"users", "sessions", "subjects", "authorizations", "restricted_zones", "devices", "charging_slots", "service_requests", "assignments", "request_events", "idempotency_keys", "background_jobs", "audits", "route_blocks"} {
		var name string
		if err := f.store.db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name); err != nil {
			t.Errorf("table %s: %v", table, err)
		}
	}
}

func TestDatabaseStateSurvivesRestart(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	created := f.createRequest(t, "req_restart", f.now.Add(time.Hour))
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, f.path)
	if err != nil {
		t.Fatal(err)
	}
	f.store = reopened
	t.Cleanup(func() { _ = reopened.Close() })
	got, err := reopened.RequestByID(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != created.ID || got.Status != domain.StatusAuthorized || got.Version != 1 {
		t.Fatalf("restored=%#v", got)
	}
	if err := reopened.Ready(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestUserAndSessionLifecycle(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	user, err := f.store.UserByEmail(ctx, "GUARDIAN@TEST")
	if err != nil {
		t.Fatal(err)
	}
	if user.ID != "usr_guardian" || user.Role != domain.RoleGuardian || !user.Active {
		t.Fatalf("user=%#v", user)
	}
	session := domain.Session{ID: "ses_1", UserID: user.ID, TokenHash: "digest", CreatedAt: f.now, ExpiresAt: f.now.Add(time.Hour), LastSeenAt: f.now}
	if err := f.store.CreateSession(ctx, session); err != nil {
		t.Fatal(err)
	}
	got, joined, err := f.store.SessionByTokenHash(ctx, "digest")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "ses_1" || joined.ID != user.ID {
		t.Fatalf("session=%#v user=%#v", got, joined)
	}
	if err := f.store.TouchSession(ctx, session.ID, f.now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := f.store.RevokeSession(ctx, session.ID, f.now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	got, _, err = f.store.SessionByTokenHash(ctx, "digest")
	if err != nil {
		t.Fatal(err)
	}
	if got.RevokedAt == nil {
		t.Fatal("revocation not persisted")
	}
	if err := f.store.TouchSession(ctx, session.ID, f.now.Add(3*time.Minute)); !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("touch revoked=%v", err)
	}
}

func TestExpiredSessionsAreDeleted(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for index, offset := range []time.Duration{-time.Hour, time.Hour} {
		session := domain.Session{ID: fmt.Sprintf("ses_%d", index), UserID: "usr_guardian", TokenHash: fmt.Sprintf("hash_%d", index), CreatedAt: f.now.Add(-2 * time.Hour), ExpiresAt: f.now.Add(offset), LastSeenAt: f.now}
		if err := f.store.CreateSession(ctx, session); err != nil {
			t.Fatal(err)
		}
	}
	deleted, err := f.store.DeleteExpiredSessions(ctx, f.now)
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 1 {
		t.Fatalf("deleted=%d", deleted)
	}
	if _, _, err := f.store.SessionByTokenHash(ctx, "hash_0"); !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("expired lookup=%v", err)
	}
	if _, _, err := f.store.SessionByTokenHash(ctx, "hash_1"); err != nil {
		t.Fatalf("active lookup=%v", err)
	}
}

func TestAuthorizationRoundTripAndRevocation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	got, err := f.store.AuthorizationByID(ctx, "auth_1")
	if err != nil {
		t.Fatal(err)
	}
	if got.SubjectID != "sub_1" || len(got.Scope) != 2 || len(got.ZoneIDs) != 2 {
		t.Fatalf("auth=%#v", got)
	}
	if err := f.store.RevokeAuthorization(ctx, got.ID, f.now); err != nil {
		t.Fatal(err)
	}
	got, err = f.store.AuthorizationByID(ctx, got.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.RevokedAt == nil {
		t.Fatal("not revoked")
	}
	if err := f.store.RevokeAuthorization(ctx, "missing", f.now); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing revoke=%v", err)
	}
}

func TestCreateRequestWritesAllTransactionalRecords(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	created := f.createRequest(t, "req_atomic", f.now.Add(time.Hour))
	for table, want := range map[string]int{"service_requests": 1, "request_events": 1, "idempotency_keys": 1, "audits": 1} {
		var count int
		if err := f.store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != want {
			t.Errorf("%s count=%d", table, count)
		}
	}
	record, err := f.store.FindIdempotency(ctx, f.guardian.UserID, "POST", "/v1/requests", "key-req_atomic")
	if err != nil {
		t.Fatal(err)
	}
	if record.ResourceID != created.ID || record.StatusCode != 201 {
		t.Fatalf("record=%#v", record)
	}
}

func TestCreateRequestIdempotencyReplayAndConflict(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	request := f.createRequest(t, "req_replay", f.now.Add(time.Hour))
	params := CreateRequestParams{Request: request, Actor: f.guardian, RequestID: "http-2", Idempotency: IdempotencyRecord{ActorID: f.guardian.UserID, Method: "POST", Path: "/v1/requests", Key: "key-req_replay", RequestHash: "hash-req_replay", StatusCode: 201, CreatedAt: f.now, ExpiresAt: f.now.Add(time.Hour)}}
	got, replay, err := f.store.CreateRequest(ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	if !replay || got.ID != request.ID {
		t.Fatalf("got=%#v replay=%v", got, replay)
	}
	params.Idempotency.RequestHash = "different"
	if _, _, err := f.store.CreateRequest(ctx, params); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("conflict=%v", err)
	}
	var count int
	_ = f.store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM service_requests`).Scan(&count)
	if count != 1 {
		t.Fatalf("count=%d", count)
	}
}

func TestCreateRequestRollsBackOnRelatedWriteFailure(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	request := domain.ServiceRequest{ID: "req_bad", SubjectID: "sub_1", CreatedBy: "missing_user", AuthorizationID: "auth_1", Kind: domain.KindGuidance, Status: domain.StatusAuthorized, Priority: domain.PriorityRoutine, Risk: domain.RiskPending, OriginZone: "zone_a", DestinationZone: "zone_b", WindowStart: f.now.Add(time.Hour), WindowEnd: f.now.Add(2 * time.Hour), Version: 1, CreatedAt: f.now, UpdatedAt: f.now}
	_, _, err := f.store.CreateRequest(ctx, CreateRequestParams{Request: request, Actor: domain.Principal{UserID: "missing_user", Role: domain.RoleGuardian}, RequestID: "http", Idempotency: IdempotencyRecord{ActorID: "missing_user", Method: "POST", Path: "/v1/requests", Key: "bad-key", RequestHash: "hash", StatusCode: 201, CreatedAt: f.now, ExpiresAt: f.now.Add(time.Hour)}})
	if err == nil {
		t.Fatal("expected foreign key failure")
	}
	var count int
	_ = f.store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM service_requests WHERE id='req_bad'`).Scan(&count)
	if count != 0 {
		t.Fatalf("partial request count=%d", count)
	}
}

func TestTransitionUsesOptimisticVersionAndWritesEvent(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	request := f.createRequest(t, "req_transition", f.now.Add(time.Hour))
	updated, err := f.store.TransitionRequest(ctx, TransitionParams{RequestID: request.ID, Actor: f.dispatcher, ExpectedVersion: 1, To: domain.StatusRiskAssessed, Risk: domain.RiskHigh, Reason: "high risk", RequestIDHeader: "http-risk", At: f.now})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != domain.StatusRiskAssessed || updated.Risk != domain.RiskHigh || updated.Version != 2 {
		t.Fatalf("updated=%#v", updated)
	}
	if _, err := f.store.TransitionRequest(ctx, TransitionParams{RequestID: request.ID, Actor: f.dispatcher, ExpectedVersion: 1, To: domain.StatusQueued, At: f.now}); !errors.Is(err, domain.ErrVersion) {
		t.Fatalf("stale transition=%v", err)
	}
	var count int
	_ = f.store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM request_events WHERE request_id=?`, request.ID).Scan(&count)
	if count != 2 {
		t.Fatalf("events=%d", count)
	}
}

func TestRequestListFiltersPaginatesAndSorts(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.createRequest(t, "req_low", f.now.Add(3*time.Hour))
	high := f.createRequest(t, "req_high", f.now.Add(2*time.Hour))
	_, err := f.store.db.ExecContext(ctx, `UPDATE service_requests SET priority=100 WHERE id=?`, high.ID)
	if err != nil {
		t.Fatal(err)
	}
	items, total, err := f.store.ListRequests(ctx, RequestFilter{SubjectID: "sub_1", Page: domain.Page{Limit: 1, Sort: "priority", Order: "desc"}})
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(items) != 1 || items[0].ID != "req_high" {
		t.Fatalf("total=%d items=%#v", total, items)
	}
	items, total, err = f.store.ListRequests(ctx, RequestFilter{Kind: domain.KindDelivery, Page: domain.Page{Limit: 10}})
	if err != nil {
		t.Fatal(err)
	}
	if total != 0 || len(items) != 0 {
		t.Fatalf("delivery total=%d", total)
	}
}

func TestAssignmentReservesAndReleasesDeviceAtomically(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	request := f.queueRequest(t, "req_assign", f.now.Add(time.Hour))
	assignment := domain.Assignment{ID: "asn_1", RequestID: request.ID, DeviceID: "dev_1", AssignedBy: f.dispatcher.UserID, WindowStart: request.WindowStart, WindowEnd: request.WindowEnd, Active: true, Version: 1, CreatedAt: f.now}
	got, err := f.store.AssignDevice(ctx, AssignParams{Assignment: assignment, Actor: f.dispatcher, RequestVersion: request.Version, DeviceVersion: 1, RequestID: "http-assign", At: f.now})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "asn_1" {
		t.Fatalf("assignment=%#v", got)
	}
	updated, err := f.store.RequestByID(ctx, request.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != domain.StatusAssigned || updated.Version != 4 {
		t.Fatalf("request=%#v", updated)
	}
	device, err := f.store.DeviceByID(ctx, "dev_1")
	if err != nil {
		t.Fatal(err)
	}
	if device.Status != domain.DeviceAssigned || device.Version != 2 {
		t.Fatalf("device=%#v", device)
	}
	if err := f.store.ReleaseAssignment(ctx, request.ID, f.now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	device, err = f.store.DeviceByID(ctx, "dev_1")
	if err != nil {
		t.Fatal(err)
	}
	if device.Status != domain.DeviceOnline || device.Version != 3 {
		t.Fatalf("released device=%#v", device)
	}
}

func TestConcurrentAssignmentsPreserveSingleDeviceInvariant(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	first := f.queueRequest(t, "req_concurrent_a", f.now.Add(time.Hour))
	second := f.queueRequest(t, "req_concurrent_b", f.now.Add(time.Hour))
	start := make(chan struct{})
	results := make(chan error, 2)
	var group sync.WaitGroup
	for index, request := range []domain.ServiceRequest{first, second} {
		index, request := index, request
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			_, err := f.store.AssignDevice(ctx, AssignParams{Assignment: domain.Assignment{ID: fmt.Sprintf("asn_%d", index), RequestID: request.ID, DeviceID: "dev_1", AssignedBy: f.dispatcher.UserID, WindowStart: request.WindowStart, WindowEnd: request.WindowEnd, Active: true, Version: 1, CreatedAt: f.now}, Actor: f.dispatcher, RequestVersion: request.Version, DeviceVersion: 1, RequestID: fmt.Sprintf("http-%d", index), At: f.now})
			results <- err
		}()
	}
	close(start)
	group.Wait()
	close(results)
	successes := 0
	failures := 0
	for err := range results {
		if err == nil {
			successes++
		} else {
			failures++
		}
	}
	if successes != 1 || failures != 1 {
		t.Fatalf("successes=%d failures=%d", successes, failures)
	}
	var active int
	_ = f.store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM assignments WHERE device_id='dev_1' AND active=1`).Scan(&active)
	if active != 1 {
		t.Fatalf("active assignments=%d", active)
	}
}

func (f fixture) executeRequest(t *testing.T, id string, start time.Time) domain.ServiceRequest {
	t.Helper()
	queued := f.queueRequest(t, id, start)
	assignment := domain.Assignment{ID: "asn_" + id, RequestID: queued.ID, DeviceID: "dev_1", AssignedBy: f.dispatcher.UserID, WindowStart: queued.WindowStart, WindowEnd: queued.WindowEnd, Active: true, Version: 1, CreatedAt: f.now}
	if _, err := f.store.AssignDevice(context.Background(), AssignParams{Assignment: assignment, Actor: f.dispatcher, RequestVersion: queued.Version, DeviceVersion: 1, RequestID: "http-assign", At: f.now}); err != nil {
		t.Fatal(err)
	}
	assigned, err := f.store.RequestByID(context.Background(), queued.ID)
	if err != nil {
		t.Fatal(err)
	}
	arrived, err := f.store.TransitionRequest(context.Background(), TransitionParams{RequestID: id, Actor: f.dispatcher, ExpectedVersion: assigned.Version, To: domain.StatusArrived, Reason: "arrived", RequestIDHeader: "http-arrive", At: f.now})
	if err != nil {
		t.Fatal(err)
	}
	executing, err := f.store.TransitionRequest(context.Background(), TransitionParams{RequestID: id, Actor: f.dispatcher, ExpectedVersion: arrived.Version, To: domain.StatusExecuting, Reason: "executing", RequestIDHeader: "http-start", At: f.now})
	if err != nil {
		t.Fatal(err)
	}
	return executing
}

func TestCompleteRequestEnqueuesNotificationInSameTransaction(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	executing := f.executeRequest(t, "req_complete_atomic", f.now.Add(time.Hour))
	notification := domain.Job{Kind: domain.JobNotify, AggregateID: executing.ID, IdempotencyKey: "complete:" + executing.ID, Payload: `{"event":"completed"}`, Status: domain.JobPending, MaxAttempts: 5, AvailableAt: f.now, CreatedAt: f.now, UpdatedAt: f.now}
	completed, err := f.store.CompleteRequest(ctx, TransitionParams{RequestID: executing.ID, Actor: f.dispatcher, ExpectedVersion: executing.Version, To: domain.StatusCompleted, Reason: "服务对象已安全到达目标区域", RequestIDHeader: "http-complete", At: f.now}, notification)
	if err != nil {
		t.Fatalf("complete=%v", err)
	}
	if completed.Status != domain.StatusCompleted || completed.Version != executing.Version+1 {
		t.Fatalf("completed=%#v", completed)
	}
	device, err := f.store.DeviceByID(ctx, "dev_1")
	if err != nil {
		t.Fatal(err)
	}
	if device.Status != domain.DeviceOnline {
		t.Fatalf("device not released=%#v", device)
	}
	var jobCount int
	if err := f.store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM background_jobs WHERE aggregate_id=? AND kind='notify'`, executing.ID).Scan(&jobCount); err != nil {
		t.Fatal(err)
	}
	if jobCount != 1 {
		t.Fatalf("notification job count=%d", jobCount)
	}
}

func TestJobClaimRetryCompleteAndRecovery(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	job := domain.Job{Kind: domain.JobNotify, AggregateID: "req_1", IdempotencyKey: "notify-1", Payload: `{"event":"done"}`, Status: domain.JobPending, MaxAttempts: 2, AvailableAt: f.now, CreatedAt: f.now, UpdatedAt: f.now}
	if err := f.store.EnqueueJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	if err := f.store.EnqueueJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	claimed, err := f.store.ClaimJob(ctx, "worker-a", f.now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if claimed.Status != domain.JobLeased || claimed.Attempts != 1 || claimed.LeaseOwner != "worker-a" {
		t.Fatalf("claimed=%#v", claimed)
	}
	failed, err := f.store.FailJob(ctx, claimed.ID, "worker-a", "temporary", f.now)
	if err != nil {
		t.Fatal(err)
	}
	if failed.Status != domain.JobPending || failed.LastError != "temporary" {
		t.Fatalf("failed=%#v", failed)
	}
	claimed, err = f.store.ClaimJob(ctx, "worker-b", failed.AvailableAt, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.CompleteJob(ctx, claimed.ID, "worker-b", failed.AvailableAt); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.ClaimJob(ctx, "worker-c", failed.AvailableAt, time.Minute); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unexpected next job=%v", err)
	}
}

func TestAuditRoundTrip(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	record := domain.AuditRecord{ActorID: f.dispatcher.UserID, ActorRole: f.dispatcher.Role, ObjectType: "service_request", ObjectID: "req_1", Action: "sensitive.read", Result: "success", RequestID: "http-1", Metadata: `{"purpose":"dispatch"}`, CreatedAt: f.now}
	if err := f.store.WriteAudit(ctx, record); err != nil {
		t.Fatal(err)
	}
	items, err := f.store.ListAudits(ctx, "service_request", "req_1", domain.Page{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Action != "sensitive.read" || items[0].RequestID != "http-1" {
		t.Fatalf("items=%#v", items)
	}
}
