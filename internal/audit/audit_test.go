package audit

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/domain"
	"github.com/11DingKing/caremesh-dispatch/internal/requestctx"
)

type captureWriter struct {
	records []domain.AuditRecord
	err     error
}

func (w *captureWriter) WriteAudit(_ context.Context, record domain.AuditRecord) error {
	if w.err != nil {
		return w.err
	}
	w.records = append(w.records, record)
	return nil
}

func TestRecorderPersistsSanitizedMetadata(t *testing.T) {
	t.Parallel()
	writer := &captureWriter{}
	now := time.Date(2026, 8, 26, 8, 0, 0, 0, time.UTC)
	recorder := New(writer, func() time.Time { return now })
	ctx := requestctx.WithRequestID(context.Background(), "request-123")
	actor := domain.Principal{UserID: "usr_1", Role: domain.RoleDispatcher}
	err := recorder.Record(ctx, actor, "service_request", "req_1", "takeover", "success", map[string]any{"reason": "route blocked", "token": "secret", "password_hash": "hash", "safe": 7})
	if err != nil {
		t.Fatal(err)
	}
	if len(writer.records) != 1 {
		t.Fatalf("records=%d", len(writer.records))
	}
	record := writer.records[0]
	if record.RequestID != "request-123" || record.ActorID != "usr_1" || record.Action != "takeover" || !record.CreatedAt.Equal(now) {
		t.Fatalf("record=%#v", record)
	}
	var metadata map[string]any
	if err := json.Unmarshal([]byte(record.Metadata), &metadata); err != nil {
		t.Fatal(err)
	}
	if metadata["token"] != "[REDACTED]" || metadata["password_hash"] != "[REDACTED]" || metadata["reason"] != "route blocked" {
		t.Fatalf("metadata=%#v", metadata)
	}
}

func TestRecorderRejectsMissingFields(t *testing.T) {
	t.Parallel()
	recorder := New(&captureWriter{}, time.Now)
	if err := recorder.Record(context.Background(), domain.Principal{}, "request", "id", "", "success", nil); err == nil {
		t.Fatal("empty action accepted")
	}
	if err := recorder.Record(context.Background(), domain.Principal{}, "request", "id", "read", "", nil); err == nil {
		t.Fatal("empty result accepted")
	}
}

func TestRecorderPropagatesWriterFailure(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("disk unavailable")
	recorder := New(&captureWriter{err: sentinel}, time.Now)
	err := recorder.Record(context.Background(), domain.Principal{}, "request", "id", "read", "failure", nil)
	if !errors.Is(err, sentinel) {
		t.Fatalf("error=%v", err)
	}
}

func TestNilRecorderFailsSafely(t *testing.T) {
	t.Parallel()
	var recorder *Recorder
	if err := recorder.Record(context.Background(), domain.Principal{}, "request", "id", "read", "success", nil); err == nil {
		t.Fatal("nil recorder succeeded")
	}
	recorder = New(nil, time.Now)
	if err := recorder.Record(context.Background(), domain.Principal{}, "request", "id", "read", "success", nil); err == nil {
		t.Fatal("nil writer succeeded")
	}
}
