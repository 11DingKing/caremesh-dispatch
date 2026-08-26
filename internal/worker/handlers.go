package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/11DingKing/caremesh-dispatch/internal/domain"
	"github.com/11DingKing/caremesh-dispatch/internal/storage"
)

type OperationsHandler struct {
	store  *storage.Store
	logger *slog.Logger
}

func NewOperationsHandler(store *storage.Store, logger *slog.Logger) *OperationsHandler {
	return &OperationsHandler{store: store, logger: logger}
}

func (h *OperationsHandler) Handle(ctx context.Context, job domain.Job) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(job.Payload), &payload); err != nil {
		return fmt.Errorf("decode job payload: %w", err)
	}
	switch job.Kind {
	case domain.JobNotify:
		return h.notify(ctx, job, payload)
	case domain.JobCompensate:
		return h.compensate(ctx, job, payload)
	case domain.JobReschedule:
		return h.reschedule(ctx, job, payload)
	case domain.JobHumanEscalate:
		return h.escalate(ctx, job, payload)
	default:
		return fmt.Errorf("unsupported job kind %s", job.Kind)
	}
}

func (h *OperationsHandler) notify(ctx context.Context, job domain.Job, payload map[string]any) error {
	request, err := h.store.RequestByID(ctx, job.AggregateID)
	if err != nil {
		return err
	}
	if request.Status != domain.StatusCompleted && request.Status != domain.StatusCancelled {
		return fmt.Errorf("notification aggregate is in unexpected status %s", request.Status)
	}
	h.logger.InfoContext(ctx, "notification recorded", "request_id", request.ID, "event", payload["event"])
	return nil
}

func (h *OperationsHandler) compensate(ctx context.Context, job domain.Job, payload map[string]any) error {
	_, err := h.store.RequestByID(ctx, job.AggregateID)
	if err != nil {
		return err
	}
	if err := h.store.ReleaseAssignment(ctx, job.AggregateID, job.UpdatedAt); err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	h.logger.InfoContext(ctx, "request resources compensated", "request_id", job.AggregateID, "reason", payload["reason"])
	return nil
}

func (h *OperationsHandler) reschedule(ctx context.Context, job domain.Job, payload map[string]any) error {
	request, err := h.store.RequestByID(ctx, job.AggregateID)
	if err != nil {
		return err
	}
	if request.Status != domain.StatusQueued && request.Status != domain.StatusAssigned {
		return fmt.Errorf("request %s cannot be rescheduled from %s", request.ID, request.Status)
	}
	h.logger.InfoContext(ctx, "request awaits safe reallocation", "request_id", request.ID, "cause", payload["cause"])
	return nil
}

func (h *OperationsHandler) escalate(ctx context.Context, job domain.Job, payload map[string]any) error {
	request, err := h.store.RequestByID(ctx, job.AggregateID)
	if err != nil {
		return err
	}
	h.logger.WarnContext(ctx, "request escalated for human handling", "request_id", request.ID, "status", request.Status, "cause", payload["cause"])
	return nil
}
