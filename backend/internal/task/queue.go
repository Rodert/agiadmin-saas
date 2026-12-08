package task

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"agiadmin/backend/internal/billing"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const LeaseDuration = 90 * time.Second

var ErrNoJob = errors.New("no runnable task job")
var ErrLeaseLost = errors.New("task job lease is no longer valid")
var ErrTaskFinalized = errors.New("task is already finalized")

type Job struct {
	ID            int64
	JobKey        string
	TenantID      int64
	TaskID        int64
	ConsumptionID *int64
	AssetID       *int64
	Stage         string
	Status        string
	Payload       []byte
	Attempts      int
	LeaseToken    string
}

// Claim takes one provider job. Expired jobs are failed and their reserved
// points released before another job is claimed.
func Claim(ctx context.Context, db *gorm.DB) (Job, error) {
	var claimed Job
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var expired []struct {
			ID            int64
			TenantID      int64
			TaskID        int64
			ConsumptionID *int64
		}
		if err := tx.Raw(`SELECT id,tenant_id,task_id,consumption_id
FROM ai_task_job
WHERE stage='provider' AND status='running' AND lease_until<=UTC_TIMESTAMP(6)
ORDER BY id LIMIT 50 FOR UPDATE SKIP LOCKED`).Scan(&expired).Error; err != nil {
			return err
		}
		for _, row := range expired {
			// Lease expiry after possible upstream acceptance is unknown, not a
			// definite failure: keep points reserved for reconciliation.
			if err := tx.Exec(`UPDATE ai_task_job SET status='unknown',lease_token=<redacted>,lease_until=NULL,last_error='lease expired; upstream result unknown' WHERE id=?`, row.ID).Error; err != nil {
				return err
			}
			if err := tx.Exec(`UPDATE ai_task SET status='unknown' WHERE tenant_id=? AND id=? AND status IN ('queued','running','retry_wait')`, row.TenantID, row.TaskID).Error; err != nil {
				return err
			}
		}

		var candidate Job
		result := tx.Raw(`SELECT id,job_key,tenant_id,task_id,consumption_id,asset_id,stage,status,payload,attempts
FROM ai_task_job
WHERE stage='provider' AND status='pending' AND next_run_at<=UTC_TIMESTAMP(6)
ORDER BY priority DESC,next_run_at,id
LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&candidate)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return nil
		}

		var token [16]byte
		if _, err := rand.Read(token[:]); err != nil {
			return err
		}
		candidate.LeaseToken = hex.EncodeToString(token[:])
		updated := tx.Exec(`UPDATE ai_task_job
SET status='running',attempts=attempts+1,lease_token=?,lease_until=DATE_ADD(UTC_TIMESTAMP(6),INTERVAL 90 SECOND)
WHERE id=? AND status='pending'`, candidate.LeaseToken, candidate.ID)
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected != 1 {
			return ErrLeaseLost
		}
		if err := tx.Exec(`UPDATE ai_task SET status='running',progress=10
WHERE tenant_id=? AND id=? AND status='queued'`, candidate.TenantID, candidate.TaskID).Error; err != nil {
			return err
		}
		candidate.Status = "running"
		candidate.Attempts++
		claimed = candidate
		return nil
	})
	if err != nil {
		return Job{}, err
	}
	if claimed.ID == 0 {
		return Job{}, ErrNoJob
	}
	return claimed, nil
}

func Complete(ctx context.Context, db *gorm.DB, jobID int64, token string) error {
	return CompleteWithResults(ctx, db, jobID, token, billing.FinalizeInput{Success: true}, nil)
}

// CompleteWithResults stores outputs, settles points, and closes the job in
// one transaction.
func CompleteWithResults(ctx context.Context, db *gorm.DB, jobID int64, token string, result billing.FinalizeInput, outputs []Output) error {
	if jobID <= 0 || token == "" || !result.Success {
		return ErrLeaseLost
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row struct {
			TenantID      int64
			TaskID        int64
			ConsumptionID *int64
		}
		if err := tx.Table("ai_task_job").Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("tenant_id,task_id,consumption_id").
			Where("id=? AND status='running' AND lease_token=? AND lease_until>UTC_TIMESTAMP(6)", jobID, token).
			Take(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrLeaseLost
			}
			return err
		}
		if len(outputs) > 0 {
			if err := storeOutputsTx(ctx, tx, jobID, token, outputs); err != nil {
				return err
			}
		}
		if row.ConsumptionID != nil {
			if err := billing.FinalizeTx(ctx, tx, *row.ConsumptionID, result); err != nil {
				return err
			}
		} else if err := completeTaskWithoutConsumption(tx, row.TenantID, row.TaskID, result); err != nil {
			return err
		}
		updated := tx.Exec(`UPDATE ai_task_job SET status='done',lease_token=NULL,lease_until=NULL
WHERE id=? AND status='running' AND lease_token=? AND lease_until>UTC_TIMESTAMP(6)`, jobID, token)
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected != 1 {
			return ErrLeaseLost
		}
		return nil
	})
}

// Fail closes a provider job and releases its reserved points atomically.
func Fail(ctx context.Context, db *gorm.DB, jobID int64, token, reason string) error {
	if jobID <= 0 || token == "" {
		return ErrLeaseLost
	}
	if reason == "" {
		reason = "任务执行失败"
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row struct {
			TenantID      int64
			TaskID        int64
			ConsumptionID *int64
		}
		if err := tx.Table("ai_task_job").Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("tenant_id,task_id,consumption_id").
			Where("id=? AND status='running' AND lease_token=? AND lease_until>UTC_TIMESTAMP(6)", jobID, token).Take(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrLeaseLost
			}
			return err
		}
		return failJobTx(ctx, tx, jobID, row.TenantID, row.TaskID, row.ConsumptionID, reason)
	})
}

func failJobTx(ctx context.Context, tx *gorm.DB, jobID, tenantID, taskID int64, consumptionID *int64, reason string) error {
	if consumptionID != nil {
		if err := billing.FinalizeTx(ctx, tx, *consumptionID, billing.FinalizeInput{Reason: reason}); err != nil {
			return err
		}
	} else if err := failTaskWithoutConsumption(tx, tenantID, taskID, reason); err != nil {
		return err
	}
	return tx.Exec(`UPDATE ai_task_job SET status='failed',lease_token=NULL,lease_until=NULL,last_error=?
WHERE id=? AND status='running'`, reason, jobID).Error
}

func completeTaskWithoutConsumption(tx *gorm.DB, tenantID, taskID int64, result billing.FinalizeInput) error {
	status := "success"
	event := "success"
	reason := result.Reason
	if !result.Success {
		status = "failed"
		event = "failed"
		if reason == "" {
			reason = "任务执行失败"
		}
	} else if reason == "" {
		reason = "任务完成"
	}
	updated := tx.Exec(`UPDATE ai_task SET status=?,progress=100,finished_at=UTC_TIMESTAMP(6)
WHERE tenant_id=? AND id=? AND status IN ('queued','running')`, status, tenantID, taskID)
	if updated.Error != nil {
		return updated.Error
	}
	if updated.RowsAffected != 1 {
		return ErrTaskFinalized
	}
	return tx.Exec(`INSERT INTO task_event (tenant_id,task_id,actor,event_type,detail)
VALUES (?,?,'system',?,JSON_OBJECT('reason',?))`, tenantID, taskID, event, reason).Error
}

func failTaskWithoutConsumption(tx *gorm.DB, tenantID, taskID int64, reason string) error {
	updated := tx.Exec(`UPDATE ai_task SET status='failed',progress=100,finished_at=UTC_TIMESTAMP(6)
WHERE tenant_id=? AND id=? AND status IN ('queued','running')`, tenantID, taskID)
	if updated.Error != nil {
		return updated.Error
	}
	if updated.RowsAffected != 1 {
		return ErrTaskFinalized
	}
	return tx.Exec(`INSERT INTO task_event (tenant_id,task_id,actor,event_type,detail)
VALUES (?,?,'system','failed',JSON_OBJECT('reason',?))`, tenantID, taskID, reason).Error
}
