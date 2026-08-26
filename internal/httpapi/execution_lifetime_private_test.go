package httpapi_test

import (
	"net/http"
	"testing"
	"time"
)

func TestStartedExecutionOutlivesHTTPRequest(t *testing.T) {
	f := newAPIFixture(t)
	guardian := f.login(t, "guardian@example.test")
	dispatcher := f.login(t, "dispatcher@example.test")
	attendant := f.login(t, "attendant@example.test")
	start := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	body := map[string]any{"subject_id": "sub_demo", "authorization_id": "auth_demo", "kind": "guidance", "priority": 50, "origin_zone": "zone_lobby", "destination_zone": "zone_care", "window_start": start.Format(time.RFC3339), "window_end": start.Add(time.Hour).Format(time.RFC3339), "notes": "持续执行观察"}
	status, _, created := f.request(t, http.MethodPost, "/v1/requests", guardian, body, map[string]string{"Idempotency-Key": "execution-lifetime-private"})
	if status != http.StatusCreated {
		t.Fatalf("create=%d %#v", status, created)
	}
	id := created["id"].(string)
	f.request(t, http.MethodPost, "/v1/requests/"+id+"/risk", dispatcher, map[string]any{"risk": "medium", "expected_version": 1, "reason": "现场陪同风险"}, nil)
	f.request(t, http.MethodPost, "/v1/requests/"+id+"/queue", dispatcher, map[string]any{"expected_version": 2}, nil)
	f.request(t, http.MethodPost, "/v1/requests/"+id+"/assign", dispatcher, map[string]any{"device_id": "dev_orbit", "request_version": 3, "device_version": 1}, nil)
	f.request(t, http.MethodPost, "/v1/requests/"+id+"/arrive", attendant, map[string]any{"expected_version": 4}, nil)
	status, _, executing := f.request(t, http.MethodPost, "/v1/requests/"+id+"/start", attendant, map[string]any{"expected_version": 5}, nil)
	if status != http.StatusOK || executing["status"] != "executing" {
		t.Fatalf("start=%d %#v", status, executing)
	}
	time.Sleep(20 * time.Millisecond)
	if !f.app.Coordinator.Active(id) {
		t.Fatal("executing request lost its active coordinator run when HTTP request ended")
	}
}
