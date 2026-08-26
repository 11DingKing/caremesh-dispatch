package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/domain"
)

func (s *Store) CreateZone(ctx context.Context, zone domain.RestrictedZone) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO restricted_zones(id,name,requires_escort,minimum_risk_level,active) VALUES(?,?,?,?,?)`, zone.ID, zone.Name, boolInt(zone.RequiresEscort), zone.MinimumRiskLevel, boolInt(zone.Active))
	if err != nil {
		return fmt.Errorf("create zone: %w", err)
	}
	return nil
}

func (s *Store) ZoneByID(ctx context.Context, id string) (domain.RestrictedZone, error) {
	var zone domain.RestrictedZone
	var escort, active int
	err := s.db.QueryRowContext(ctx, `SELECT id,name,requires_escort,minimum_risk_level,active FROM restricted_zones WHERE id=?`, id).Scan(&zone.ID, &zone.Name, &escort, &zone.MinimumRiskLevel, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return zone, domain.ErrNotFound
	}
	if err != nil {
		return zone, fmt.Errorf("read zone: %w", err)
	}
	zone.RequiresEscort = escort == 1
	zone.Active = active == 1
	return zone, nil
}

func (s *Store) CreateDevice(ctx context.Context, device domain.Device) error {
	capabilities, err := json.Marshal(device.Capabilities)
	if err != nil {
		return fmt.Errorf("encode device capabilities: %w", err)
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO devices(id,label,capabilities_json,status,battery_percent,current_zone,version,last_seen_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?)`, device.ID, device.Label, string(capabilities), device.Status, device.BatteryPercent, device.CurrentZone, device.Version, formatTime(device.LastSeenAt), formatTime(device.UpdatedAt))
	if err != nil {
		return fmt.Errorf("create device: %w", err)
	}
	return nil
}

func (s *Store) DeviceByID(ctx context.Context, id string) (domain.Device, error) {
	return deviceByID(ctx, s.db, id)
}

func deviceByID(ctx context.Context, q querier, id string) (domain.Device, error) {
	var device domain.Device
	var capabilities, seen, updated string
	err := q.QueryRowContext(ctx, `SELECT id,label,capabilities_json,status,battery_percent,current_zone,version,last_seen_at,updated_at FROM devices WHERE id=?`, id).
		Scan(&device.ID, &device.Label, &capabilities, &device.Status, &device.BatteryPercent, &device.CurrentZone, &device.Version, &seen, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return device, domain.ErrNotFound
	}
	if err != nil {
		return device, fmt.Errorf("read device: %w", err)
	}
	if err := json.Unmarshal([]byte(capabilities), &device.Capabilities); err != nil {
		return device, fmt.Errorf("decode device capabilities: %w", err)
	}
	if device.LastSeenAt, err = parseTime(seen); err != nil {
		return device, err
	}
	if device.UpdatedAt, err = parseTime(updated); err != nil {
		return device, err
	}
	return device, nil
}

func (s *Store) UpdateDeviceReport(ctx context.Context, id string, expectedVersion int64, status domain.DeviceStatus, battery int, zone string, at time.Time) (domain.Device, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE devices SET status=?,battery_percent=?,current_zone=?,version=version+1,last_seen_at=?,updated_at=? WHERE id=? AND version=?`, status, battery, zone, formatTime(at), formatTime(at), id, expectedVersion)
	if err != nil {
		return domain.Device{}, fmt.Errorf("update device report: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return domain.Device{}, fmt.Errorf("update device rows: %w", err)
	}
	if count != 1 {
		return domain.Device{}, domain.ErrVersion
	}
	return s.DeviceByID(ctx, id)
}

func (s *Store) ReportOfflineAndReschedule(ctx context.Context, id string, expectedVersion int64, battery int, zone string, at time.Time) (domain.Device, error) {
	device, err := s.UpdateDeviceReport(ctx, id, expectedVersion, domain.DeviceOffline, battery, zone, at)
	if err != nil {
		return domain.Device{}, err
	}
	job := domain.Job{Kind: domain.JobReschedule, AggregateID: id, IdempotencyKey: fmt.Sprintf("device-offline:%s:%d", id, expectedVersion), Payload: `{"reason":"device_offline"}`, Status: domain.JobPending, MaxAttempts: 5, AvailableAt: at, CreatedAt: at, UpdatedAt: at}
	if err := s.EnqueueJob(ctx, job); err != nil {
		return domain.Device{}, fmt.Errorf("enqueue offline reschedule: %w", err)
	}
	return device, nil
}

type AssignParams struct {
	Assignment     domain.Assignment
	Actor          domain.Principal
	RequestVersion int64
	DeviceVersion  int64
	RequestID      string
	At             time.Time
}

func (s *Store) AssignDevice(ctx context.Context, params AssignParams) (domain.Assignment, error) {
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		request, err := requestByID(ctx, tx, params.Assignment.RequestID)
		if err != nil {
			return err
		}
		if request.Version != params.RequestVersion {
			return domain.ErrVersion
		}
		if request.Status != domain.StatusQueued {
			return &domain.ConflictError{Resource: request.ID, Reason: "request is not queued"}
		}
		device, err := deviceByID(ctx, tx, params.Assignment.DeviceID)
		if err != nil {
			return err
		}
		if device.Version != params.DeviceVersion {
			return domain.ErrVersion
		}
		if err := device.Available(request.Kind, minimumBattery(request.Kind), params.At); err != nil {
			return err
		}
		var overlap int
		err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM assignments WHERE device_id=? AND active=1 AND window_start < ? AND window_end > ?`, device.ID, formatTime(params.Assignment.WindowEnd), formatTime(params.Assignment.WindowStart)).Scan(&overlap)
		if err != nil {
			return fmt.Errorf("check assignment overlap: %w", err)
		}
		if overlap > 0 {
			return &domain.ConflictError{Resource: device.ID, Reason: "device has an overlapping assignment"}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO assignments(id,request_id,device_id,assigned_by,window_start,window_end,active,version,created_at,released_at) VALUES(?,?,?,?,?,?,1,1,?,NULL)`, params.Assignment.ID, request.ID, device.ID, params.Actor.UserID, formatTime(params.Assignment.WindowStart), formatTime(params.Assignment.WindowEnd), formatTime(params.At))
		if err != nil {
			return fmt.Errorf("insert assignment: %w", err)
		}
		result, err := tx.ExecContext(ctx, `UPDATE devices SET status='assigned',version=version+1,updated_at=? WHERE id=? AND version=?`, formatTime(params.At), device.ID, device.Version)
		if err != nil {
			return fmt.Errorf("reserve device: %w", err)
		}
		if count, _ := result.RowsAffected(); count != 1 {
			return domain.ErrVersion
		}
		result, err = tx.ExecContext(ctx, `UPDATE service_requests SET status='assigned',version=version+1,updated_at=? WHERE id=? AND version=?`, formatTime(params.At), request.ID, request.Version)
		if err != nil {
			return fmt.Errorf("mark request assigned: %w", err)
		}
		if count, _ := result.RowsAffected(); count != 1 {
			return domain.ErrVersion
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO request_events(request_id,actor_id,from_status,to_status,reason,request_id_header,created_at) VALUES(?,?,?,?,?,?,?)`, request.ID, params.Actor.UserID, request.Status, domain.StatusAssigned, "device assigned by dispatcher", params.RequestID, formatTime(params.At))
		if err != nil {
			return fmt.Errorf("insert assignment event: %w", err)
		}
		return nil
	})
	return params.Assignment, err
}

func minimumBattery(kind domain.RequestKind) int {
	switch kind {
	case domain.KindDelivery:
		return 35
	case domain.KindGuidance:
		return 25
	case domain.KindCompanion:
		return 20
	case domain.KindInspection:
		return 30
	default:
		return 100
	}
}

func (s *Store) ReleaseAssignment(ctx context.Context, requestID string, at time.Time) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		return releaseAssignmentTx(ctx, tx, requestID, at)
	})
}

func releaseAssignmentTx(ctx context.Context, tx *sql.Tx, requestID string, at time.Time) error {
	var assignmentID, deviceID string
	err := tx.QueryRowContext(ctx, `SELECT id,device_id FROM assignments WHERE request_id=? AND active=1`, requestID).Scan(&assignmentID, &deviceID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("find active assignment: %w", err)
	}
	result, err := tx.ExecContext(ctx, `UPDATE assignments SET active=0,version=version+1,released_at=? WHERE id=? AND active=1`, formatTime(at), assignmentID)
	if err != nil {
		return fmt.Errorf("release assignment: %w", err)
	}
	if count, _ := result.RowsAffected(); count != 1 {
		return domain.ErrVersion
	}
	result, err = tx.ExecContext(ctx, `UPDATE devices SET status='online',version=version+1,updated_at=? WHERE id=? AND status='assigned'`, formatTime(at), deviceID)
	if err != nil {
		return fmt.Errorf("release device: %w", err)
	}
	if count, _ := result.RowsAffected(); count != 1 {
		return domain.ErrVersion
	}
	return nil
}
