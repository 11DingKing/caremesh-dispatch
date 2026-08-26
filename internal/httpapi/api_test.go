package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/bootstrap"
	"github.com/11DingKing/caremesh-dispatch/internal/config"
)

type apiFixture struct {
	app    *bootstrap.App
	server *httptest.Server
	client *http.Client
}

func newAPIFixture(t *testing.T) apiFixture {
	t.Helper()
	cfg := config.Config{Address: ":0", DatabasePath: filepath.Join(t.TempDir(), "api.db"), SessionTTL: time.Hour, WorkerInterval: time.Second, WorkerLease: 10 * time.Second, ShutdownWait: time.Second, ReadTimeout: time.Second, WriteTimeout: time.Second, MaxBodyBytes: 1 << 20, LogLevel: "error", SeedDemo: true}
	app, err := bootstrap.Build(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(app.Server.Handler)
	t.Cleanup(func() { server.Close(); _ = app.Store.Close() })
	return apiFixture{app: app, server: server, client: server.Client()}
}

func (f apiFixture) request(t *testing.T, method, path, token string, body any, headers map[string]string) (int, http.Header, map[string]any) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequest(method, f.server.URL+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	payload := map[string]any{}
	if resp.StatusCode != http.StatusNoContent {
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if len(data) > 0 {
			if err := json.Unmarshal(data, &payload); err != nil {
				t.Fatalf("decode %s: %v body=%s", path, err, data)
			}
		}
	}
	return resp.StatusCode, resp.Header, payload
}

func (f apiFixture) login(t *testing.T, email string) string {
	t.Helper()
	status, _, payload := f.request(t, http.MethodPost, "/v1/login", "", map[string]any{"email": email, "password": "caremesh-dev-password1"}, map[string]string{"X-Request-ID": "login-request-123"})
	if status != http.StatusOK {
		t.Fatalf("login status=%d payload=%#v", status, payload)
	}
	token, ok := payload["token"].(string)
	if !ok || token == "" {
		t.Fatalf("token payload=%#v", payload)
	}
	return token
}

func TestHealthAndReadinessEndpoints(t *testing.T) {
	f := newAPIFixture(t)
	status, headers, payload := f.request(t, http.MethodGet, "/healthz", "", nil, map[string]string{"X-Request-ID": "health-request-123"})
	if status != http.StatusOK || payload["status"] != "alive" {
		t.Fatalf("health status=%d payload=%#v", status, payload)
	}
	if headers.Get("X-Request-ID") != "health-request-123" {
		t.Fatalf("request id=%q", headers.Get("X-Request-ID"))
	}
	status, _, payload = f.request(t, http.MethodGet, "/readyz", "", nil, nil)
	if status != http.StatusOK || payload["status"] != "ready" {
		t.Fatalf("ready status=%d payload=%#v", status, payload)
	}
}

func TestLoginFailureUsesStableErrorContract(t *testing.T) {
	f := newAPIFixture(t)
	status, headers, payload := f.request(t, http.MethodPost, "/v1/login", "", map[string]any{"email": "dispatcher@example.test", "password": "incorrect-password-1"}, map[string]string{"X-Request-ID": "failed-login-123"})
	if status != http.StatusUnauthorized {
		t.Fatalf("status=%d payload=%#v", status, payload)
	}
	if headers.Get("X-Request-ID") != "failed-login-123" {
		t.Fatalf("header=%q", headers.Get("X-Request-ID"))
	}
	failure, ok := payload["error"].(map[string]any)
	if !ok {
		t.Fatalf("error payload=%#v", payload)
	}
	if failure["code"] != "unauthenticated" || failure["request_id"] != "failed-login-123" {
		t.Fatalf("error=%#v", failure)
	}
}

func TestProtectedEndpointRequiresBearerSession(t *testing.T) {
	f := newAPIFixture(t)
	status, headers, payload := f.request(t, http.MethodGet, "/v1/requests/req_missing", "", nil, map[string]string{"X-Request-ID": "protected-123"})
	if status != http.StatusUnauthorized {
		t.Fatalf("status=%d payload=%#v", status, payload)
	}
	if headers.Get("WWW-Authenticate") == "" {
		t.Fatal("missing authenticate challenge")
	}
}

func TestLogoutRevokesToken(t *testing.T) {
	f := newAPIFixture(t)
	token := f.login(t, "guardian@example.test")
	status, _, payload := f.request(t, http.MethodPost, "/v1/logout", token, nil, nil)
	if status != http.StatusNoContent {
		t.Fatalf("logout status=%d payload=%#v", status, payload)
	}
	status, _, _ = f.request(t, http.MethodGet, "/v1/requests/anything", token, nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("revoked token status=%d", status)
	}
}

func TestRequestCreationIsIdempotentAndRoleProtected(t *testing.T) {
	f := newAPIFixture(t)
	guardian := f.login(t, "guardian@example.test")
	start := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	body := map[string]any{"subject_id": "sub_demo", "authorization_id": "auth_demo", "kind": "guidance", "priority": 10, "origin_zone": "zone_lobby", "destination_zone": "zone_care", "window_start": start.Format(time.RFC3339), "window_end": start.Add(time.Hour).Format(time.RFC3339), "notes": "引导服务"}
	headers := map[string]string{"Idempotency-Key": "create-guidance-0001", "X-Request-ID": "create-request-123"}
	status, _, created := f.request(t, http.MethodPost, "/v1/requests", guardian, body, headers)
	if status != http.StatusCreated {
		t.Fatalf("create status=%d payload=%#v", status, created)
	}
	id, ok := created["id"].(string)
	if !ok || id == "" {
		t.Fatalf("created=%#v", created)
	}
	if created["status"] != "authorized" || created["version"] != float64(1) {
		t.Fatalf("created=%#v", created)
	}
	status, responseHeaders, replayed := f.request(t, http.MethodPost, "/v1/requests", guardian, body, headers)
	if status != http.StatusOK || responseHeaders.Get("Idempotent-Replay") != "true" || replayed["id"] != id {
		t.Fatalf("replay status=%d headers=%v payload=%#v", status, responseHeaders, replayed)
	}
	changed := map[string]any{}
	for key, value := range body {
		changed[key] = value
	}
	changed["notes"] = "不同载荷"
	status, _, conflict := f.request(t, http.MethodPost, "/v1/requests", guardian, changed, headers)
	if status != http.StatusConflict {
		t.Fatalf("conflict status=%d payload=%#v", status, conflict)
	}
	status, _, denied := f.request(t, http.MethodPost, "/v1/requests/"+id+"/risk", guardian, map[string]any{"risk": "low", "expected_version": 1, "reason": "现场风险已评估"}, nil)
	if status != http.StatusForbidden {
		t.Fatalf("guardian risk status=%d payload=%#v", status, denied)
	}
}

func TestRequestMovesThroughDispatchAndExecution(t *testing.T) {
	f := newAPIFixture(t)
	guardian := f.login(t, "guardian@example.test")
	dispatcher := f.login(t, "dispatcher@example.test")
	attendant := f.login(t, "attendant@example.test")
	start := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	body := map[string]any{"subject_id": "sub_demo", "authorization_id": "auth_demo", "kind": "guidance", "priority": 50, "origin_zone": "zone_lobby", "destination_zone": "zone_care", "window_start": start.Format(time.RFC3339), "window_end": start.Add(time.Hour).Format(time.RFC3339), "notes": "陪同引导"}
	status, _, created := f.request(t, http.MethodPost, "/v1/requests", guardian, body, map[string]string{"Idempotency-Key": "lifecycle-guidance-1"})
	if status != http.StatusCreated {
		t.Fatalf("create=%d %#v", status, created)
	}
	id := created["id"].(string)
	status, _, risk := f.request(t, http.MethodPost, "/v1/requests/"+id+"/risk", dispatcher, map[string]any{"risk": "medium", "expected_version": 1, "reason": "受限区域需要现场陪同"}, nil)
	if status != http.StatusOK || risk["status"] != "risk_assessed" || risk["version"] != float64(2) {
		t.Fatalf("risk=%d %#v", status, risk)
	}
	status, _, queued := f.request(t, http.MethodPost, "/v1/requests/"+id+"/queue", dispatcher, map[string]any{"expected_version": 2}, nil)
	if status != http.StatusOK || queued["status"] != "queued" {
		t.Fatalf("queue=%d %#v", status, queued)
	}
	status, _, assignment := f.request(t, http.MethodPost, "/v1/requests/"+id+"/assign", dispatcher, map[string]any{"device_id": "dev_orbit", "request_version": 3, "device_version": 1}, nil)
	if status != http.StatusCreated || assignment["request_id"] != id {
		t.Fatalf("assign=%d %#v", status, assignment)
	}
	status, _, arrived := f.request(t, http.MethodPost, "/v1/requests/"+id+"/arrive", attendant, map[string]any{"expected_version": 4}, nil)
	if status != http.StatusOK || arrived["status"] != "arrived" {
		t.Fatalf("arrive=%d %#v", status, arrived)
	}
	status, _, executing := f.request(t, http.MethodPost, "/v1/requests/"+id+"/start", attendant, map[string]any{"expected_version": 5}, nil)
	if status != http.StatusOK || executing["status"] != "executing" {
		t.Fatalf("start=%d %#v", status, executing)
	}
	status, _, completed := f.request(t, http.MethodPost, "/v1/requests/"+id+"/complete", attendant, map[string]any{"expected_version": 6, "summary": "服务对象已安全到达目标区域"}, nil)
	if status != http.StatusOK || completed["status"] != "completed" || completed["version"] != float64(7) {
		t.Fatalf("complete=%d %#v", status, completed)
	}
	status, _, audits := f.request(t, http.MethodGet, fmt.Sprintf("/v1/audits/service_request/%s", id), dispatcher, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("audit=%d %#v", status, audits)
	}
	items, ok := audits["items"].([]any)
	if !ok || len(items) < 5 {
		t.Fatalf("audits=%#v", audits)
	}
}

func TestJSONValidationRejectsUnknownAndOversizedBodies(t *testing.T) {
	f := newAPIFixture(t)
	status, _, payload := f.request(t, http.MethodPost, "/v1/login", "", map[string]any{"email": "guardian@example.test", "password": "caremesh-dev-password1", "unexpected": true}, nil)
	if status != http.StatusBadRequest {
		t.Fatalf("unknown field status=%d payload=%#v", status, payload)
	}
	req, err := http.NewRequest(http.MethodPost, f.server.URL+"/v1/login", bytes.NewBufferString(`{"email":"`+string(bytes.Repeat([]byte("x"), 1<<20))+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("oversized status=%d", resp.StatusCode)
	}
}
