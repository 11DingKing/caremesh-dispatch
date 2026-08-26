package domain

import "time"

type Role string

const (
	RoleGuardian   Role = "guardian"
	RoleCaregiver  Role = "caregiver"
	RoleDispatcher Role = "dispatcher"
	RoleAttendant  Role = "attendant"
	RoleMaintainer Role = "maintainer"
)

func (r Role) Valid() bool {
	switch r {
	case RoleGuardian, RoleCaregiver, RoleDispatcher, RoleAttendant, RoleMaintainer:
		return true
	default:
		return false
	}
}

func (r Role) Can(action string) bool {
	switch action {
	case "request:create", "request:cancel", "request:read":
		return r == RoleGuardian || r == RoleCaregiver || r == RoleDispatcher
	case "request:risk", "request:assign", "request:takeover", "request:review":
		return r == RoleDispatcher
	case "request:arrive", "request:execute", "request:handover":
		return r == RoleAttendant || r == RoleDispatcher
	case "device:manage", "device:report":
		return r == RoleMaintainer || r == RoleDispatcher
	case "authorization:manage":
		return r == RoleGuardian || r == RoleCaregiver || r == RoleDispatcher
	case "audit:read":
		return r == RoleDispatcher
	default:
		return false
	}
}

func Authorize(role Role, action string) error {
	if !role.Valid() {
		return &PermissionError{Role: role, Action: action}
	}
	if !role.Can(action) {
		return &PermissionError{Role: role, Action: action}
	}
	return nil
}

type User struct {
	ID           string    `json:"id"`
	Email        string    `json:"email"`
	PasswordHash string    `json:"-"`
	Role         Role      `json:"role"`
	DisplayName  string    `json:"display_name"`
	Active       bool      `json:"active"`
	CreatedAt    time.Time `json:"created_at"`
}

type Session struct {
	ID         string     `json:"id"`
	UserID     string     `json:"user_id"`
	TokenHash  string     `json:"-"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	LastSeenAt time.Time  `json:"last_seen_at"`
}

func (s Session) Usable(now time.Time) error {
	if s.RevokedAt != nil {
		return ErrUnauthenticated
	}
	if !now.Before(s.ExpiresAt) {
		return ErrExpired
	}
	return nil
}

type Principal struct {
	UserID    string `json:"user_id"`
	SessionID string `json:"session_id"`
	Role      Role   `json:"role"`
	Name      string `json:"name"`
}

func (p Principal) Require(action string) error {
	return Authorize(p.Role, action)
}
