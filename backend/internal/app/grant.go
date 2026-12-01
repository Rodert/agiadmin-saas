package app

import (
	"context"
	"errors"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrImageNotGranted = errors.New("image application is not granted to tenant")

// EnableImage is a provisioning helper for local setup. Runtime grant and
// tenant activation use separate operations below.
func EnableImage(ctx context.Context, db *gorm.DB, sn string) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var site struct{ ID int64 }
		if err := tx.Table("tenant").Clauses(clause.Locking{Strength: "UPDATE"}).Where("sn=? AND status='active'", sn).Take(&site).Error; err != nil {
			return err
		}
		if err := grantImage(tx, site.ID); err != nil {
			return err
		}
		if err := enableImage(tx, site.ID, true); err != nil {
			return err
		}
		return setDefaultMembershipImage(tx, site.ID, true)
	})
}

func SetImageGrant(ctx context.Context, db *gorm.DB, sn string, granted bool) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var site struct{ ID int64 }
		if err := tx.Table("tenant").Clauses(clause.Locking{Strength: "UPDATE"}).Where("sn=? AND status='active'", sn).Take(&site).Error; err != nil {
			return err
		}
		if granted {
			return grantImage(tx, site.ID)
		}
		return tx.Table("tenant_app").Where("tenant_id=? AND app_code='image'", site.ID).Update("granted", false).Error
	})
}

type ImageSettings struct {
	Granted              bool `json:"granted"`
	Enabled              bool `json:"enabled"`
	DefaultMemberEnabled bool `json:"default_member_enabled"`
}

func Settings(ctx context.Context, db *gorm.DB, tenantID int64) (ImageSettings, error) {
	var result ImageSettings
	err := db.WithContext(ctx).Raw(`SELECT COALESCE(ta.granted,0) AS granted,COALESCE(ta.enabled,0) AS enabled,
 EXISTS(SELECT 1 FROM membership_plan p JOIN membership_plan_app pa
   ON pa.tenant_id=p.tenant_id AND pa.plan_id=p.id AND pa.app_code='image'
   WHERE p.tenant_id=? AND p.is_default=1 AND p.status='active') AS default_member_enabled
 FROM tenant t LEFT JOIN tenant_app ta ON ta.tenant_id=t.id AND ta.app_code='image'
 WHERE t.id=?`, tenantID, tenantID).Scan(&result).Error
	return result, err
}

func SetTenantEnabled(ctx context.Context, db *gorm.DB, tenantID int64, enabled bool) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockTenant(tx, tenantID); err != nil {
			return err
		}
		if err := requireImageGrant(tx, tenantID); err != nil {
			return err
		}
		return enableImage(tx, tenantID, enabled)
	})
}

func SetDefaultMembershipEnabled(ctx context.Context, db *gorm.DB, tenantID int64, enabled bool) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockTenant(tx, tenantID); err != nil {
			return err
		}
		if err := requireImageGrant(tx, tenantID); err != nil {
			return err
		}
		return setDefaultMembershipImage(tx, tenantID, enabled)
	})
}

func grantImage(tx *gorm.DB, tenantID int64) error {
	return tx.Exec(`INSERT INTO tenant_app (tenant_id,app_code,granted,enabled) VALUES (?,'image',1,0)
 ON DUPLICATE KEY UPDATE granted=1`, tenantID).Error
}

func lockTenant(tx *gorm.DB, tenantID int64) error {
	var tenant struct{ ID int64 }
	return tx.Table("tenant").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=? AND status='active'", tenantID).Take(&tenant).Error
}

func requireImageGrant(tx *gorm.DB, tenantID int64) error {
	var granted bool
	err := tx.Table("tenant_app").Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("granted").Where("tenant_id=? AND app_code='image' AND granted=1 AND (expires_at IS NULL OR expires_at>UTC_TIMESTAMP(6))", tenantID).Take(&granted).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrImageNotGranted
	}
	return err
}

func enableImage(tx *gorm.DB, tenantID int64, enabled bool) error {
	return tx.Table("tenant_app").Where("tenant_id=? AND app_code='image' AND granted=1", tenantID).Update("enabled", enabled).Error
}

func setDefaultMembershipImage(tx *gorm.DB, tenantID int64, enabled bool) error {
	var plan struct{ ID int64 }
	if err := tx.Table("membership_plan").Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("tenant_id=? AND is_default=1 AND status='active'", tenantID).Take(&plan).Error; err != nil {
		return err
	}
	if !enabled {
		return tx.Exec("DELETE FROM membership_plan_app WHERE tenant_id=? AND plan_id=? AND app_code='image'", tenantID, plan.ID).Error
	}
	return tx.Exec(`INSERT INTO membership_plan_app (tenant_id,plan_id,app_code,entitlement)
 VALUES (?,?,'image',JSON_OBJECT()) ON DUPLICATE KEY UPDATE app_code='image'`, tenantID, plan.ID).Error
}
