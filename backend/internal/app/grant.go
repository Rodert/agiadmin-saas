package app

import (
	"context"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// EnableImage grants the tenant the application and explicitly assigns it to its free plan.
func EnableImage(ctx context.Context, db *gorm.DB, sn string) error {
	return SetImageGrant(ctx, db, sn, true)
}

func SetImageGrant(ctx context.Context, db *gorm.DB, sn string, granted bool) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var site struct{ ID int64 }
		if err := tx.Table("tenant").Clauses(clause.Locking{Strength: "UPDATE"}).Where("sn=? AND status='active'", sn).Take(&site).Error; err != nil {
			return err
		}
		if !granted {
			return tx.Table("tenant_app").Where("tenant_id=? AND app_code='image'", site.ID).Update("granted", false).Error
		}
		var plan struct{ ID int64 }
		if err := tx.Table("membership_plan").Where("tenant_id=? AND is_default AND status='active'", site.ID).Take(&plan).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO tenant_app (tenant_id,app_code,granted,enabled) VALUES (?,'image',1,1)
 ON DUPLICATE KEY UPDATE granted=1,enabled=1`, site.ID).Error; err != nil {
			return err
		}
		return tx.Exec(`INSERT INTO membership_plan_app (tenant_id,plan_id,app_code,entitlement)
 VALUES (?,?,'image',JSON_OBJECT()) ON DUPLICATE KEY UPDATE app_code='image'`, site.ID, plan.ID).Error
	})
}
