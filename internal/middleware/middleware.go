package middleware

import (
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/auth"
	"github.com/11DingKing/caremesh-dispatch/internal/requestctx"
	"github.com/11DingKing/caremesh-dispatch/internal/security"
)

type Middleware struct {
	auth   *auth.Service
	logger *slog.Logger
}

func New(authService *auth.Service, logger *slog.Logger) *Middleware {
	return &Middleware{auth: authService, logger: logger}
}

func (m *Middleware) RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		value := requestctx.NormalizeRequestID(r.Header.Get("X-Request-ID"))
		w.Header().Set("X-Request-ID", value)
		next.ServeHTTP(w, r.WithContext(requestctx.WithRequestID(r.Context(), value)))
	})
}

func (m *Middleware) Logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		capture := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(capture, r)
		m.logger.InfoContext(r.Context(), "http request", "request_id", requestctx.RequestID(r.Context()), "method", r.Method, "path", r.URL.Path, "status", capture.status, "bytes", capture.bytes, "duration_ms", time.Since(started).Milliseconds())
	})
}

func (m *Middleware) Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				m.logger.ErrorContext(r.Context(), "panic recovered", "request_id", requestctx.RequestID(r.Context()), "panic", recovered, "stack", string(debug.Stack()))
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":{"code":"internal","message":"internal service error","request_id":"` + requestctx.RequestID(r.Context()) + `"}}`))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (m *Middleware) Authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, err := security.ParseBearer(r.Header.Get("Authorization"))
		if err != nil {
			writeUnauthorized(w, requestctx.RequestID(r.Context()))
			return
		}
		principal, err := m.auth.Authenticate(r.Context(), token)
		if err != nil {
			writeUnauthorized(w, requestctx.RequestID(r.Context()))
			return
		}
		next.ServeHTTP(w, r.WithContext(requestctx.WithPrincipal(r.Context(), principal)))
	})
}

func (m *Middleware) Chain(next http.Handler) http.Handler {
	return m.Recover(m.RequestID(m.Logging(next)))
}

func writeUnauthorized(w http.ResponseWriter, requestID string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("WWW-Authenticate", `Bearer realm="caremesh"`)
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"error":{"code":"unauthenticated","message":"valid login session required","request_id":"` + requestID + `"}}`))
}

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(value []byte) (int, error) {
	count, err := w.ResponseWriter.Write(value)
	w.bytes += count
	return count, err
}

func ClientIP(r *http.Request) string {
	if forwarded := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-For"), ",")[0]); forwarded != "" {
		return forwarded
	}
	return r.RemoteAddr
}
