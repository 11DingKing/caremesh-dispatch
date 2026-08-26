package bootstrap

import (
	"context"
	"fmt"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/domain"
	"github.com/11DingKing/caremesh-dispatch/internal/security"
	"github.com/11DingKing/caremesh-dispatch/internal/storage"
)

func SeedDevelopment(ctx context.Context, store *storage.Store, now time.Time) error {
	count, err := store.CountRows(ctx, "users")
	if err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	hash, err := security.HashPassword("caremesh-dev-password1")
	if err != nil {
		return err
	}
	users := []domain.User{
		{ID: "usr_guardian", Email: "guardian@example.test", PasswordHash: hash, Role: domain.RoleGuardian, DisplayName: "示例监护人", Active: true, CreatedAt: now},
		{ID: "usr_caregiver", Email: "caregiver@example.test", PasswordHash: hash, Role: domain.RoleCaregiver, DisplayName: "示例照护员", Active: true, CreatedAt: now},
		{ID: "usr_dispatcher", Email: "dispatcher@example.test", PasswordHash: hash, Role: domain.RoleDispatcher, DisplayName: "示例调度员", Active: true, CreatedAt: now},
		{ID: "usr_attendant", Email: "attendant@example.test", PasswordHash: hash, Role: domain.RoleAttendant, DisplayName: "示例值守员", Active: true, CreatedAt: now},
		{ID: "usr_maintainer", Email: "maintainer@example.test", PasswordHash: hash, Role: domain.RoleMaintainer, DisplayName: "示例维护员", Active: true, CreatedAt: now},
	}
	for _, user := range users {
		if err := store.CreateUser(ctx, user); err != nil {
			return fmt.Errorf("seed %s: %w", user.Email, err)
		}
	}
	if err := store.CreateSubject(ctx, "sub_demo", "subject-demo-001", "示例服务对象", true, now); err != nil {
		return err
	}
	zones := []domain.RestrictedZone{
		{ID: "zone_lobby", Name: "公共大厅", MinimumRiskLevel: domain.RiskLow, Active: true},
		{ID: "zone_care", Name: "照护区域", RequiresEscort: true, MinimumRiskLevel: domain.RiskMedium, Active: true},
		{ID: "zone_supply", Name: "物资交接区", MinimumRiskLevel: domain.RiskLow, Active: true},
	}
	for _, zone := range zones {
		if err := store.CreateZone(ctx, zone); err != nil {
			return err
		}
	}
	devices := []domain.Device{
		{ID: "dev_orbit", Label: "Orbit-01", Capabilities: []string{"guidance", "companion"}, Status: domain.DeviceOnline, BatteryPercent: 84, CurrentZone: "zone_lobby", Version: 1, LastSeenAt: now, UpdatedAt: now},
		{ID: "dev_carry", Label: "Carry-01", Capabilities: []string{"delivery", "inspection"}, Status: domain.DeviceOnline, BatteryPercent: 91, CurrentZone: "zone_supply", Version: 1, LastSeenAt: now, UpdatedAt: now},
	}
	for _, device := range devices {
		if err := store.CreateDevice(ctx, device); err != nil {
			return err
		}
	}
	authorization := domain.Authorization{ID: "auth_demo", SubjectID: "sub_demo", GrantedBy: "usr_guardian", Scope: []domain.RequestKind{domain.KindCompanion, domain.KindGuidance, domain.KindDelivery, domain.KindInspection}, ZoneIDs: []string{"zone_lobby", "zone_care", "zone_supply"}, ValidFrom: now.Add(-time.Hour), ValidUntil: now.Add(365 * 24 * time.Hour), Reason: "开发环境演示授权", CreatedAt: now}
	if err := store.CreateAuthorization(ctx, authorization); err != nil {
		return err
	}
	return nil
}
