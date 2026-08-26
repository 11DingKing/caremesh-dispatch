package domain

import "time"

type DeviceStatus string

const (
	DeviceOnline      DeviceStatus = "online"
	DeviceOffline     DeviceStatus = "offline"
	DeviceCharging    DeviceStatus = "charging"
	DeviceAssigned    DeviceStatus = "assigned"
	DeviceMaintenance DeviceStatus = "maintenance"
)

type Device struct {
	ID             string       `json:"id"`
	Label          string       `json:"label"`
	Capabilities   []string     `json:"capabilities"`
	Status         DeviceStatus `json:"status"`
	BatteryPercent int          `json:"battery_percent"`
	CurrentZone    string       `json:"current_zone"`
	Version        int64        `json:"version"`
	LastSeenAt     time.Time    `json:"last_seen_at"`
	UpdatedAt      time.Time    `json:"updated_at"`
}

func (d Device) Available(kind RequestKind, minimumBattery int, now time.Time) error {
	if d.Status != DeviceOnline && d.Status != DeviceCharging {
		return &ConflictError{Resource: d.ID, Reason: "device is not online"}
	}
	if d.BatteryPercent < minimumBattery {
		return &ConflictError{Resource: d.ID, Reason: "battery is below task minimum"}
	}
	if now.Sub(d.LastSeenAt) > 2*time.Minute {
		return &ConflictError{Resource: d.ID, Reason: "device heartbeat is stale"}
	}
	for _, capability := range d.Capabilities {
		if capability == string(kind) || capability == "all" {
			return nil
		}
	}
	return &ConflictError{Resource: d.ID, Reason: "device lacks required capability"}
}

type Authorization struct {
	ID         string        `json:"id"`
	SubjectID  string        `json:"subject_id"`
	GrantedBy  string        `json:"granted_by"`
	Scope      []RequestKind `json:"scope"`
	ZoneIDs    []string      `json:"zone_ids"`
	ValidFrom  time.Time     `json:"valid_from"`
	ValidUntil time.Time     `json:"valid_until"`
	RevokedAt  *time.Time    `json:"revoked_at,omitempty"`
	Reason     string        `json:"reason"`
	CreatedAt  time.Time     `json:"created_at"`
}

func (a Authorization) Allows(kind RequestKind, zones []string, at time.Time) error {
	if a.RevokedAt != nil {
		return ErrForbidden
	}
	if at.Before(a.ValidFrom) || !at.Before(a.ValidUntil) {
		return ErrExpired
	}
	kindAllowed := false
	for _, allowed := range a.Scope {
		if allowed == kind {
			kindAllowed = true
			break
		}
	}
	if !kindAllowed {
		return ErrForbidden
	}
	allowedZones := make(map[string]struct{}, len(a.ZoneIDs))
	for _, zone := range a.ZoneIDs {
		allowedZones[zone] = struct{}{}
	}
	for _, zone := range zones {
		if _, ok := allowedZones[zone]; !ok {
			return &ConflictError{Resource: zone, Reason: "authorization does not cover zone"}
		}
	}
	return nil
}

type Assignment struct {
	ID          string     `json:"id"`
	RequestID   string     `json:"request_id"`
	DeviceID    string     `json:"device_id"`
	AssignedBy  string     `json:"assigned_by"`
	WindowStart time.Time  `json:"window_start"`
	WindowEnd   time.Time  `json:"window_end"`
	Active      bool       `json:"active"`
	Version     int64      `json:"version"`
	CreatedAt   time.Time  `json:"created_at"`
	ReleasedAt  *time.Time `json:"released_at,omitempty"`
}

func WindowsOverlap(aStart, aEnd, bStart, bEnd time.Time) bool {
	return aStart.Before(bEnd) && bStart.Before(aEnd)
}

type RestrictedZone struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	RequiresEscort   bool      `json:"requires_escort"`
	MinimumRiskLevel RiskLevel `json:"minimum_risk_level"`
	Active           bool      `json:"active"`
}

type ChargingSlot struct {
	ID        string `json:"id"`
	ZoneID    string `json:"zone_id"`
	DeviceID  string `json:"device_id,omitempty"`
	Version   int64  `json:"version"`
	Available bool   `json:"available"`
}
