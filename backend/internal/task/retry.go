package task

import (
	"context"
	"errors"
	"gorm.io/gorm"
	"time"
)

func Heartbeat(ctx context.Context, db *gorm.DB, jobID int64, token string) error {
	r := db.WithContext(ctx).Exec(`UPDATE ai_task_job SET heartbeat_at=UTC_TIMESTAMP(6),lease_until=DATE_ADD(UTC_TIMESTAMP(6),INTERVAL 90 SECOND) WHERE id=? AND status='running' AND lease_token=?`, jobID, token)
	if r.Error != nil {
		return r.Error
	}
	if r.RowsAffected != 1 {
		return ErrLeaseLost
	}
	return nil
}

// RetryOrDead requeues a definitely-not-accepted failure with exponential
// backoff, or moves it to dead-letter state. Points stay reserved until a
// definite success/failure is reconciled.
func RetryOrDead(ctx context.Context, db *gorm.DB, jobID int64, token, reason string) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row struct {
			TenantID, TaskID      int64
			Attempts, MaxAttempts int
		}
		if err := tx.Raw(`SELECT tenant_id,task_id,attempts,max_attempts FROM ai_task_job WHERE id=? AND status='running' AND lease_token=? FOR UPDATE`, jobID, token).Scan(&row).Error; err != nil {
			return err
		}
		if row.TaskID == 0 {
			return ErrLeaseLost
		}
		if row.Attempts >= row.MaxAttempts {
			if err := tx.Exec(`UPDATE ai_task_job SET status='dead',dead_at=UTC_TIMESTAMP(6),lease_token=NULL,lease_until=NULL,last_error=? WHERE id=?`, reason, jobID).Error; err != nil {
				return err
			}
			return tx.Exec(`UPDATE ai_task SET status='dead' WHERE tenant_id=? AND id=?`, row.TenantID, row.TaskID).Error
		}
		delay := time.Duration(1<<min(row.Attempts, 6)) * 5 * time.Second
		if err := tx.Exec(`UPDATE ai_task_job SET status='pending',lease_token=NULL,lease_until=NULL,last_error=?,next_run_at=DATE_ADD(UTC_TIMESTAMP(6),INTERVAL ? SECOND) WHERE id=?`, reason, int(delay.Seconds()), jobID).Error; err != nil {
			return err
		}
		return tx.Exec(`UPDATE ai_task SET status='retry_wait' WHERE tenant_id=? AND id=?`, row.TenantID, row.TaskID).Error
	})
}

func MarkUnknown(ctx context.Context, db *gorm.DB, jobID int64, token, reason string) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row struct{ TenantID, TaskID int64 }
		if err := tx.Raw(`SELECT tenant_id,task_id FROM ai_task_job WHERE id=? AND status='running' AND lease_token=? FOR UPDATE`, jobID, token).Scan(&row).Error; err != nil {
			return err
		}
		if row.TaskID == 0 {
			return ErrLeaseLost
		}
		if err := tx.Exec(`UPDATE ai_task_job SET status='unknown',lease_token=NULL,lease_until=NULL,last_error=? WHERE id=?`, reason, jobID).Error; err != nil {
			return err
		}
		return tx.Exec(`UPDATE ai_task SET status='unknown' WHERE tenant_id=? AND id=?`, row.TenantID, row.TaskID).Error
	})
}

// ReplayDead requeues a dead-letter job only. Failed jobs already released
// their points and unknown jobs may have been accepted upstream, so neither
// may be replayed directly. Job and task move atomically; the original
// point reservation (still frozen for dead jobs) is reused.
func ReplayDead(ctx context.Context, db *gorm.DB, jobID int64) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row struct{ TenantID, TaskID int64 }
		if err := tx.Raw(`SELECT tenant_id,task_id FROM ai_task_job WHERE id=? AND status='dead' FOR UPDATE`, jobID).Scan(&row).Error; err != nil {
			return err
		}
		if row.TaskID == 0 {
			return errors.New("job is not replayable")
		}
		updated := tx.Exec(`UPDATE ai_task_job SET status='pending',attempts=0,dead_at=NULL,next_run_at=UTC_TIMESTAMP(6),last_error='' WHERE id=? AND status='dead'`, jobID)
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected != 1 {
			return errors.New("job is not replayable")
		}
		taskUpdated := tx.Exec(`UPDATE ai_task SET status='queued',finished_at=NULL WHERE tenant_id=? AND id=? AND status='dead'`, row.TenantID, row.TaskID)
		if taskUpdated.Error != nil {
			return taskUpdated.Error
		}
		if taskUpdated.RowsAffected != 1 {
			return errors.New("job is not replayable")
		}
		return nil
	})
}
