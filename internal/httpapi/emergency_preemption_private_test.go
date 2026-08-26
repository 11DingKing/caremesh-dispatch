package httpapi_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/domain"
)

func TestRejectedEmergencyAssignmentPreservesExistingReservation(t *testing.T) {
	f := newAPIFixture(t)
	guardian := f.login(t, "guardian@example.test")
	dispatcher := f.login(t, "dispatcher@example.test")
	start := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	create := func(key string, priority int) (string, int) {
		body := map[string]any{"subject_id": "sub_demo", "authorization_id": "auth_demo", "kind": "guidance", "priority": priority, "origin_zone": "zone_lobby", "destination_zone": "zone_care", "window_start": start.Format(time.RFC3339), "window_end": start.Add(time.Hour).Format(time.RFC3339), "notes": "资源裁决"}
		status, _, r := f.request(t, http.MethodPost, "/v1/requests", guardian, body, map[string]string{"Idempotency-Key": key})
		if status != 201 {
			t.Fatalf("create=%d %#v", status, r)
		}
		id := r["id"].(string)
		f.request(t, http.MethodPost, "/v1/requests/"+id+"/risk", dispatcher, map[string]any{"risk": "medium", "expected_version": 1, "reason": "风险已确认"}, nil)
		f.request(t, http.MethodPost, "/v1/requests/"+id+"/queue", dispatcher, map[string]any{"expected_version": 2}, nil)
		return id, 3
	}
	routine, rv := create("routine-preempt-private", 50)
	status, _, _ := f.request(t, http.MethodPost, "/v1/requests/"+routine+"/assign", dispatcher, map[string]any{"device_id": "dev_orbit", "request_version": rv, "device_version": 1}, nil)
	if status != 201 {
		t.Fatalf("routine assign=%d", status)
	}
	emergencyInput := map[string]any{"priority": 100}
	emergency, ev := create("emergency-preempt-private", emergencyInput["priority"].(int))
	status, _, _ = f.request(t, http.MethodPost, "/v1/requests/"+emergency+"/assign", dispatcher, map[string]any{"device_id": "dev_orbit", "request_version": ev, "device_version": 2}, nil)
	if status == 201 {
		t.Fatal("emergency assignment unexpectedly succeeded")
	}
	device, err := f.app.Store.DeviceByID(context.Background(), "dev_orbit")
	if err != nil {
		t.Fatal(err)
	}
	if device.Status != domain.DeviceAssigned {
		t.Fatalf("rejected emergency assignment released existing device: %#v", device)
	}
}
