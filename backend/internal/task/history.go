package task

import (
	"context"
	"gorm.io/gorm"
	"time"
)

type Summary struct {
	ID        int64     `json:"id"`
	TaskNo    string    `json:"task_no"`
	AppCode   string    `json:"app_code"`
	Status    string    `json:"status"`
	Progress  int       `json:"progress"`
	CreatedAt time.Time `json:"created_at"`
}

// History uses the creation time and ID of the last row as a stable cursor.
func History(ctx context.Context, db *gorm.DB, tenantID, userID, beforeID int64) ([]Summary, error) {
	query := db.WithContext(ctx).Table("ai_task").Select("id,task_no,app_code,status,progress,created_at").
		Where("tenant_id=? AND user_id=? AND created_at >= UTC_TIMESTAMP(6) - INTERVAL 3 MONTH", tenantID, userID)
	if beforeID > 0 {
		var last Summary
		if err := db.WithContext(ctx).Table("ai_task").Select("id,created_at").Where("tenant_id=? AND user_id=? AND id=?", tenantID, userID, beforeID).Take(&last).Error; err != nil {
			return nil, err
		}
		query = query.Where("(created_at,id) < (?,?)", last.CreatedAt, last.ID)
	}
	result := []Summary{}
	err := query.Order("created_at DESC,id DESC").Limit(50).Scan(&result).Error
	return result, err
}
