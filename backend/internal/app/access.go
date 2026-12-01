package app

import (
	"context"
	"fmt"
	"gorm.io/gorm"
)

func ForUser(ctx context.Context, db *gorm.DB, tenantID, userID int64) ([]string, error) {
	result := []string{}
	err := db.WithContext(ctx).Raw(`SELECT DISTINCT a.app_code FROM user_membership m
 JOIN membership_plan p ON p.tenant_id=m.tenant_id AND p.id=m.plan_id AND p.status='active'
 JOIN membership_plan_app pa ON pa.tenant_id=p.tenant_id AND pa.plan_id=p.id
 JOIN tenant_app t ON t.tenant_id=pa.tenant_id AND t.app_code=pa.app_code
 JOIN app a ON a.app_code=t.app_code AND a.status='active'
 WHERE m.tenant_id=? AND m.user_id=? AND m.state='active' AND m.starts_at<=UTC_TIMESTAMP(6)
 AND (m.ends_at IS NULL OR m.ends_at>UTC_TIMESTAMP(6)) AND t.enabled AND t.granted
 AND (t.expires_at IS NULL OR t.expires_at>UTC_TIMESTAMP(6)) ORDER BY a.app_code`, tenantID, userID).Scan(&result).Error
	if err != nil {
		return nil, fmt.Errorf("load member apps: %w", err)
	}
	return result, nil
}

// ImageGranted checks the platform authorization without depending on tenant
// activation or membership-plan assignment.
func ImageGranted(ctx context.Context, db *gorm.DB, scopeID int64) (bool, error) {
	query := db.WithContext(ctx).Table("app a").Where("a.app_code='image' AND a.status='active'")
	if scopeID != 0 {
		query = query.Joins("JOIN tenant_app t ON t.app_code=a.app_code").
			Where("t.tenant_id=? AND t.granted AND (t.expires_at IS NULL OR t.expires_at>UTC_TIMESTAMP(6))", scopeID)
	}
	var count int64
	err := query.Count(&count).Error
	return count > 0, err
}

func ImageEnabled(ctx context.Context, db *gorm.DB, tenantID int64) (bool, error) {
	var count int64
	err := db.WithContext(ctx).Table("tenant_app").Where("tenant_id=? AND app_code='image' AND granted=1 AND enabled=1 AND (expires_at IS NULL OR expires_at>UTC_TIMESTAMP(6))", tenantID).Count(&count).Error
	return count > 0, err
}
