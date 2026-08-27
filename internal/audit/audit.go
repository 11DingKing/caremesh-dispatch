package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/domain"
	"github.com/11DingKing/caremesh-dispatch/internal/requestctx"
)

type Writer interface {
	WriteAudit(context.Context, domain.AuditRecord) error
}

type Recorder struct {
	writer Writer
	now    func() time.Time
}

func New(writer Writer, now func() time.Time) *Recorder {
	return &Recorder{writer: writer, now: now}
}

func (r *Recorder) Record(ctx context.Context, actor domain.Principal, objectType, objectID, action, result string, metadata map[string]any) error {
	if r == nil || r.writer == nil {
		return fmt.Errorf("audit writer is unavailable")
	}
	if strings.TrimSpace(action) == "" || strings.TrimSpace(result) == "" {
		return fmt.Errorf("audit action and result are required")
	}
	cleaned := sanitize(metadata)
	encoded, err := json.Marshal(cleaned)
	if err != nil {
		return fmt.Errorf("encode audit metadata: %w", err)
	}
	record := domain.AuditRecord{
		ActorID: actor.UserID, ActorRole: actor.Role,
		ObjectType: objectType, ObjectID: objectID,
		Action: action, Result: result,
		RequestID: requestctx.RequestID(ctx),
		Metadata:  string(encoded), CreatedAt: r.now().UTC(),
	}
	if err := r.writer.WriteAudit(ctx, record); err != nil {
		return fmt.Errorf("persist audit record: %w", err)
	}
	return nil
}

func sanitize(values map[string]any) map[string]any {
	cleaned := make(map[string]any, len(values))
	for key, value := range values {
		lower := strings.ToLower(key)
		if strings.Contains(lower, "token") || strings.Contains(lower, "password") || strings.Contains(lower, "secret") {
			cleaned[key] = "[REDACTED]"
			continue
		}
		cleaned[key] = value
	}
	return cleaned
}
