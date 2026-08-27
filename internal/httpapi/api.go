package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/11DingKing/caremesh-dispatch/internal/auth"
	"github.com/11DingKing/caremesh-dispatch/internal/dispatch"
	"github.com/11DingKing/caremesh-dispatch/internal/domain"
	"github.com/11DingKing/caremesh-dispatch/internal/health"
	"github.com/11DingKing/caremesh-dispatch/internal/middleware"
	"github.com/11DingKing/caremesh-dispatch/internal/requestctx"
	"github.com/11DingKing/caremesh-dispatch/internal/service"
	"github.com/11DingKing/caremesh-dispatch/internal/storage"
)

type API struct {
	auth       *auth.Service
	requests   *service.RequestService
	dispatch   *dispatch.Service
	store      *storage.Store
	middleware *middleware.Middleware
	maxBody    int64
	health     *health.Handler
}

func New(authService *auth.Service, requests *service.RequestService, dispatchService *dispatch.Service, store *storage.Store, mw *middleware.Middleware, maxBody int64) *API {
	return &API{auth: authService, requests: requests, dispatch: dispatchService, store: store, middleware: mw, maxBody: maxBody, health: health.New(store)}
}

func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", a.health.Live)
	mux.HandleFunc("GET /readyz", a.health.Ready)
	mux.HandleFunc("POST /v1/login", a.login)
	mux.Handle("POST /v1/logout", a.middleware.Authenticate(http.HandlerFunc(a.logout)))
	mux.Handle("POST /v1/requests", a.middleware.Authenticate(http.HandlerFunc(a.createRequest)))
	mux.Handle("GET /v1/requests/{id}", a.middleware.Authenticate(http.HandlerFunc(a.getRequest)))
	mux.Handle("GET /v1/requests", a.middleware.Authenticate(http.HandlerFunc(a.listRequests)))
	mux.Handle("POST /v1/requests/{id}/risk", a.middleware.Authenticate(http.HandlerFunc(a.assessRisk)))
	mux.Handle("POST /v1/requests/{id}/queue", a.middleware.Authenticate(http.HandlerFunc(a.queueRequest)))
	mux.Handle("POST /v1/requests/{id}/assign", a.middleware.Authenticate(http.HandlerFunc(a.assignRequest)))
	mux.Handle("POST /v1/requests/{id}/arrive", a.middleware.Authenticate(http.HandlerFunc(a.arriveRequest)))
	mux.Handle("POST /v1/requests/{id}/start", a.middleware.Authenticate(http.HandlerFunc(a.startRequest)))
	mux.Handle("POST /v1/requests/{id}/takeover", a.middleware.Authenticate(http.HandlerFunc(a.takeoverRequest)))
	mux.Handle("POST /v1/requests/{id}/complete", a.middleware.Authenticate(http.HandlerFunc(a.completeRequest)))
	mux.Handle("POST /v1/requests/{id}/cancel", a.middleware.Authenticate(http.HandlerFunc(a.cancelRequest)))
	mux.Handle("POST /v1/devices/{id}/report", a.middleware.Authenticate(http.HandlerFunc(a.reportDevice)))
	mux.Handle("GET /v1/audits/{type}/{id}", a.middleware.Authenticate(http.HandlerFunc(a.listAudits)))
	return a.middleware.Chain(mux)
}

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := a.decode(w, r, &input); err != nil {
		a.writeError(w, r, err)
		return
	}
	result, err := a.auth.Login(r.Context(), input.Email, input.Password)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	a.write(w, http.StatusOK, result)
}

func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	principal, _ := requestctx.Principal(r.Context())
	if err := a.auth.Logout(r.Context(), principal); err != nil {
		a.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) createRequest(w http.ResponseWriter, r *http.Request) {
	var input service.CreateRequestInput
	if err := a.decode(w, r, &input); err != nil {
		a.writeError(w, r, err)
		return
	}
	principal, _ := requestctx.Principal(r.Context())
	result, replay, err := a.requests.Create(r.Context(), principal, r.Header.Get("Idempotency-Key"), input)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	status := http.StatusCreated
	if replay {
		status = http.StatusOK
		w.Header().Set("Idempotent-Replay", "true")
	}
	a.write(w, status, result)
}

func (a *API) getRequest(w http.ResponseWriter, r *http.Request) {
	principal, _ := requestctx.Principal(r.Context())
	result, err := a.requests.Get(r.Context(), principal, r.PathValue("id"))
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	a.write(w, http.StatusOK, result)
}

func (a *API) listRequests(w http.ResponseWriter, r *http.Request) {
	principal, _ := requestctx.Principal(r.Context())
	page := domain.Page{Limit: queryInt(r, "limit", 25), Offset: queryInt(r, "offset", 0), Sort: r.URL.Query().Get("sort"), Order: r.URL.Query().Get("order")}
	filter := storage.RequestFilter{SubjectID: r.URL.Query().Get("subject_id"), Kind: domain.RequestKind(r.URL.Query().Get("kind")), Page: page}
	if raw := r.URL.Query().Get("status"); raw != "" {
		for _, value := range strings.Split(raw, ",") {
			filter.Statuses = append(filter.Statuses, domain.RequestStatus(strings.TrimSpace(value)))
		}
	}
	items, total, err := a.requests.List(r.Context(), principal, filter)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	a.write(w, http.StatusOK, map[string]any{"items": items, "total": total, "limit": page.Normalize().Limit, "offset": page.Normalize().Offset})
}

func (a *API) assessRisk(w http.ResponseWriter, r *http.Request) {
	var input service.RiskInput
	if err := a.decode(w, r, &input); err != nil {
		a.writeError(w, r, err)
		return
	}
	principal, _ := requestctx.Principal(r.Context())
	result, err := a.requests.AssessRisk(r.Context(), principal, r.PathValue("id"), input)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	a.write(w, http.StatusOK, result)
}

func (a *API) queueRequest(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ExpectedVersion int64 `json:"expected_version"`
	}
	if err := a.decode(w, r, &input); err != nil {
		a.writeError(w, r, err)
		return
	}
	principal, _ := requestctx.Principal(r.Context())
	result, err := a.requests.Queue(r.Context(), principal, r.PathValue("id"), input.ExpectedVersion)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	a.write(w, http.StatusOK, result)
}

func (a *API) assignRequest(w http.ResponseWriter, r *http.Request) {
	var input dispatch.AssignInput
	if err := a.decode(w, r, &input); err != nil {
		a.writeError(w, r, err)
		return
	}
	principal, _ := requestctx.Principal(r.Context())
	result, err := a.dispatch.Assign(r.Context(), principal, r.PathValue("id"), input)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	a.write(w, http.StatusCreated, result)
}

func (a *API) arriveRequest(w http.ResponseWriter, r *http.Request) {
	a.simpleVersionTransition(w, r, a.dispatch.MarkArrived)
}
func (a *API) startRequest(w http.ResponseWriter, r *http.Request) {
	a.simpleVersionTransition(w, r, a.dispatch.Start)
}

func (a *API) simpleVersionTransition(w http.ResponseWriter, r *http.Request, fn func(context.Context, domain.Principal, string, int64) (domain.ServiceRequest, error)) {
	var input struct {
		ExpectedVersion int64 `json:"expected_version"`
	}
	if err := a.decode(w, r, &input); err != nil {
		a.writeError(w, r, err)
		return
	}
	principal, _ := requestctx.Principal(r.Context())
	result, err := fn(r.Context(), principal, r.PathValue("id"), input.ExpectedVersion)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	a.write(w, http.StatusOK, result)
}

func (a *API) takeoverRequest(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ExpectedVersion int64  `json:"expected_version"`
		Reason          string `json:"reason"`
	}
	if err := a.decode(w, r, &input); err != nil {
		a.writeError(w, r, err)
		return
	}
	principal, _ := requestctx.Principal(r.Context())
	result, err := a.dispatch.Takeover(r.Context(), principal, r.PathValue("id"), input.ExpectedVersion, input.Reason)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	a.write(w, http.StatusOK, result)
}

func (a *API) completeRequest(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ExpectedVersion int64  `json:"expected_version"`
		Summary         string `json:"summary"`
	}
	if err := a.decode(w, r, &input); err != nil {
		a.writeError(w, r, err)
		return
	}
	principal, _ := requestctx.Principal(r.Context())
	result, err := a.dispatch.Complete(r.Context(), principal, r.PathValue("id"), input.ExpectedVersion, input.Summary)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	a.write(w, http.StatusOK, result)
}

func (a *API) cancelRequest(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ExpectedVersion int64  `json:"expected_version"`
		Reason          string `json:"reason"`
	}
	if err := a.decode(w, r, &input); err != nil {
		a.writeError(w, r, err)
		return
	}
	principal, _ := requestctx.Principal(r.Context())
	result, err := a.requests.Cancel(r.Context(), principal, r.PathValue("id"), input.ExpectedVersion, input.Reason)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	a.write(w, http.StatusOK, result)
}

func (a *API) reportDevice(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ExpectedVersion int64               `json:"expected_version"`
		Status          domain.DeviceStatus `json:"status"`
		Battery         int                 `json:"battery_percent"`
		Zone            string              `json:"zone"`
	}
	if err := a.decode(w, r, &input); err != nil {
		a.writeError(w, r, err)
		return
	}
	principal, _ := requestctx.Principal(r.Context())
	result, err := a.dispatch.ReportDevice(r.Context(), principal, r.PathValue("id"), input.ExpectedVersion, input.Status, input.Battery, input.Zone)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	a.write(w, http.StatusOK, result)
}

func (a *API) listAudits(w http.ResponseWriter, r *http.Request) {
	principal, _ := requestctx.Principal(r.Context())
	if err := principal.Require("audit:read"); err != nil {
		a.writeError(w, r, err)
		return
	}
	items, err := a.store.ListAudits(r.Context(), r.PathValue("type"), r.PathValue("id"), domain.Page{Limit: queryInt(r, "limit", 25), Offset: queryInt(r, "offset", 0)})
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	a.write(w, http.StatusOK, map[string]any{"items": items})
}

func (a *API) decode(w http.ResponseWriter, r *http.Request, target any) error {
	r.Body = http.MaxBytesReader(w, r.Body, a.maxBody)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		if errors.Is(err, io.EOF) {
			return &domain.FieldError{Field: "body", Message: "JSON body is required"}
		}
		return &domain.FieldError{Field: "body", Message: err.Error()}
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return &domain.FieldError{Field: "body", Message: "must contain one JSON object"}
	}
	return nil
}

func (a *API) write(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (a *API) writeError(w http.ResponseWriter, r *http.Request, err error) {
	status, code, message := http.StatusInternalServerError, "internal", "internal service error"
	switch {
	case errors.Is(err, domain.ErrInvalid):
		status, code, message = http.StatusBadRequest, "invalid", err.Error()
	case errors.Is(err, domain.ErrUnauthenticated), errors.Is(err, domain.ErrExpired):
		status, code, message = http.StatusUnauthorized, "unauthenticated", "valid login session required"
	case errors.Is(err, domain.ErrForbidden):
		status, code, message = http.StatusForbidden, "forbidden", "action is not permitted"
	case errors.Is(err, domain.ErrNotFound):
		status, code, message = http.StatusNotFound, "not_found", "resource was not found"
	case errors.Is(err, domain.ErrConflict), errors.Is(err, domain.ErrVersion), errors.Is(err, domain.ErrTerminal):
		status, code, message = http.StatusConflict, "conflict", err.Error()
	case errors.Is(err, context.DeadlineExceeded):
		status, code, message = http.StatusGatewayTimeout, "timeout", "operation timed out"
	case errors.Is(err, domain.ErrUnavailable):
		status, code, message = http.StatusServiceUnavailable, "unavailable", "dependency unavailable"
	}
	a.write(w, status, map[string]any{"error": map[string]any{"code": code, "message": message, "request_id": requestctx.RequestID(r.Context())}})
}

func queryInt(r *http.Request, key string, fallback int) int {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return value
}
