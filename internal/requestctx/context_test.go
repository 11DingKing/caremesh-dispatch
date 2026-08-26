package requestctx

import (
	"context"
	"strings"
	"testing"

	"github.com/11DingKing/caremesh-dispatch/internal/domain"
)

func TestNormalizeRequestID(t *testing.T) {
	t.Parallel()
	valid := []string{"request-123", "abc_def.456", "ABCDEFGH"}
	for _, value := range valid {
		if got := NormalizeRequestID(value); got != value {
			t.Errorf("%q -> %q", value, got)
		}
	}
	invalid := []string{"", "short", "contains space", "contains/slash", strings.Repeat("x", 81), "请求编号123"}
	for _, value := range invalid {
		got := NormalizeRequestID(value)
		if got == value || !strings.HasPrefix(got, "req-") {
			t.Errorf("invalid %q -> %q", value, got)
		}
	}
}

func TestRequestIDContext(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	if got := RequestID(ctx); got != "unknown" {
		t.Fatalf("default=%q", got)
	}
	ctx = WithRequestID(ctx, "incoming-123")
	if got := RequestID(ctx); got != "incoming-123" {
		t.Fatalf("got=%q", got)
	}
}

func TestPrincipalContext(t *testing.T) {
	t.Parallel()
	principal := domain.Principal{UserID: "usr_1", SessionID: "ses_1", Role: domain.RoleDispatcher, Name: "Dispatcher"}
	if _, ok := Principal(context.Background()); ok {
		t.Fatal("unexpected principal")
	}
	ctx := WithPrincipal(context.Background(), principal)
	got, ok := Principal(ctx)
	if !ok || got != principal {
		t.Fatalf("got=%#v ok=%v", got, ok)
	}
}

func TestNewRequestIDUniqueness(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for index := 0; index < 100; index++ {
		value := NewRequestID()
		if !strings.HasPrefix(value, "req-") {
			t.Fatalf("value=%q", value)
		}
		if seen[value] {
			t.Fatalf("duplicate=%q", value)
		}
		seen[value] = true
	}
}
