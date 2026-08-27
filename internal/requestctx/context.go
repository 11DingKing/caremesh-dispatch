package requestctx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"

	"github.com/11DingKing/caremesh-dispatch/internal/domain"
)

type contextKey string

const (
	requestIDKey contextKey = "request-id"
	principalKey contextKey = "principal"
)

func NewRequestID() string {
	buffer := make([]byte, 12)
	if _, err := rand.Read(buffer); err != nil {
		return "req-unavailable"
	}
	return "req-" + hex.EncodeToString(buffer)
}

func NormalizeRequestID(value string) string {
	value = strings.TrimSpace(value)
	if len(value) < 8 || len(value) > 80 {
		return NewRequestID()
	}
	for _, current := range value {
		if !(current == '-' || current == '_' || current == '.' || current >= '0' && current <= '9' || current >= 'a' && current <= 'z' || current >= 'A' && current <= 'Z') {
			return NewRequestID()
		}
	}
	return value
}

func WithRequestID(ctx context.Context, value string) context.Context {
	return context.WithValue(ctx, requestIDKey, NormalizeRequestID(value))
}

func RequestID(ctx context.Context) string {
	if value, ok := ctx.Value(requestIDKey).(string); ok && value != "" {
		return value
	}
	return "unknown"
}

func WithPrincipal(ctx context.Context, principal domain.Principal) context.Context {
	return context.WithValue(ctx, principalKey, principal)
}

func Principal(ctx context.Context) (domain.Principal, bool) {
	value, ok := ctx.Value(principalKey).(domain.Principal)
	return value, ok
}
