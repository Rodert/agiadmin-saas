package billing

import (
	"context"
	"gorm.io/gorm"
)

// Strings preserve the four decimal places used by the points ledger.
type Balance struct {
	Available string `json:"available_points"`
	Frozen    string `json:"frozen_points"`
}

func UserBalance(ctx context.Context, db *gorm.DB, tenantID, userID int64) (Balance, error) {
	var balance Balance
	err := db.WithContext(ctx).Table("user").Select("available_points AS available,frozen_points AS frozen").
		Where("tenant_id=? AND id=?", tenantID, userID).Take(&balance).Error
	return balance, err
}
