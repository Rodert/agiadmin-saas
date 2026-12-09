package billing

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"regexp"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var settlementPoints = regexp.MustCompile(`^[0-9]{1,16}([.][0-9]{1,4})?$`)

var ErrSettlementConflict = errors.New("consumption is already finalized or has inconsistent balances")

// FinalizeInput describes the accounting result of one provider call. Empty
// actual values mean the reserved amount for a successful call.
type FinalizeInput struct {
	Success      bool
	TenantActual string
	UserActual   string
	Usage        json.RawMessage
	Quantity     int // delivered units (images) for the call detail row
	Reason       string
}

// Finalize settles or releases a consumption in one transaction. It is safe
// to call more than once for the same consumption.
func Finalize(ctx context.Context, db *gorm.DB, consumptionID int64, in FinalizeInput) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return FinalizeTx(ctx, tx, consumptionID, in)
	})
}

// FinalizeTx is the transaction-aware form used by task queue state changes.
func FinalizeTx(ctx context.Context, tx *gorm.DB, consumptionID int64, in FinalizeInput) error {
	if consumptionID <= 0 {
		return ErrSettlementConflict
	}
	var reference struct {
		TenantID int64
		TaskID   int64
	}
	if err := tx.WithContext(ctx).Table("consumption_log").Select("tenant_id,task_id").
		Where("id=?", consumptionID).Take(&reference).Error; err != nil {
		return err
	}
	var taskRow struct {
		Status string
	}
	if err := tx.WithContext(ctx).Table("ai_task").Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("status").Where("tenant_id=? AND id=?", reference.TenantID, reference.TaskID).Take(&taskRow).Error; err != nil {
		return err
	}
	var row struct {
		ID             int64
		TenantID       int64
		UserID         int64
		TaskID         int64
		ConsumeNo      string
		TenantReserved string
		UserReserved   string
		TenantActual   string
		UserActual     string
		BillingStatus  string
	}
	if err := tx.WithContext(ctx).Table("consumption_log").Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("id,tenant_id,user_id,task_id,consume_no,tenant_reserved,user_reserved,tenant_actual,user_actual,billing_status").
		Where("id=?", consumptionID).Take(&row).Error; err != nil {
		return err
	}
	if row.BillingStatus != "reserved" {
		return nil
	}
	if taskRow.Status != "queued" && taskRow.Status != "running" && taskRow.Status != "retry_wait" && taskRow.Status != "unknown" && taskRow.Status != "dead" {
		return ErrSettlementConflict
	}

	tenantActual := row.TenantReserved
	userActual := row.UserReserved
	entryType := "settle"
	status := "success"
	taskStatus := "success"
	reason := "任务成功结算"
	if !in.Success {
		tenantActual = "0"
		userActual = "0"
		entryType = "release"
		status = "failed"
		taskStatus = "failed"
		reason = "任务失败释放预占"
	}
	if in.Success {
		if in.TenantActual != "" {
			tenantActual = in.TenantActual
		}
		if in.UserActual != "" {
			userActual = in.UserActual
		}
		reason = in.Reason
		if reason == "" {
			reason = "任务成功结算"
		}
	}
	if !settlementPoints.MatchString(tenantActual) || !settlementPoints.MatchString(userActual) ||
		comparePoints(tenantActual, row.TenantReserved) > 0 || comparePoints(userActual, row.UserReserved) > 0 {
		return ErrSettlementConflict
	}

	var tenantRow struct {
		Available string
		Frozen    string
	}
	if err := tx.WithContext(ctx).Table("tenant").Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("available_points AS available,frozen_points AS frozen").Where("id=?", row.TenantID).Take(&tenantRow).Error; err != nil {
		return err
	}
	var userRow struct {
		Available string
		Frozen    string
	}
	if err := tx.WithContext(ctx).Table("user").Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("available_points AS available,frozen_points AS frozen").Where("tenant_id=? AND id=?", row.TenantID, row.UserID).Take(&userRow).Error; err != nil {
		return err
	}
	if comparePoints(tenantRow.Frozen, row.TenantReserved) < 0 || comparePoints(userRow.Frozen, row.UserReserved) < 0 {
		return ErrSettlementConflict
	}

	tenantAvailableAfter := addPoints(tenantRow.Available, subtractPoints(row.TenantReserved, tenantActual))
	tenantFrozenAfter := subtractPoints(tenantRow.Frozen, row.TenantReserved)
	userAvailableAfter := addPoints(userRow.Available, subtractPoints(row.UserReserved, userActual))
	userFrozenAfter := subtractPoints(userRow.Frozen, row.UserReserved)
	if err := tx.Exec(`INSERT INTO point_log
 (tenant_id,account_type,account_id,source_type,source_no,entry_type,consumption_id,
  available_before,available_delta,available_after,frozen_before,frozen_delta,frozen_after,actor_type,reason)
 VALUES (?,?,?,?,?,?,?, ?,?,?, ?,?,?, 'system',?)`,
		row.TenantID, "tenant", row.TenantID, "consumption", row.ConsumeNo, entryType, row.ID,
		tenantRow.Available, subtractPoints(row.TenantReserved, tenantActual), tenantAvailableAfter,
		tenantRow.Frozen, negatePoints(row.TenantReserved), tenantFrozenAfter, reason).Error; err != nil {
		return err
	}
	if err := tx.Exec(`INSERT INTO point_log
 (tenant_id,account_type,account_id,source_type,source_no,entry_type,consumption_id,
  available_before,available_delta,available_after,frozen_before,frozen_delta,frozen_after,actor_type,reason)
 VALUES (?,?,?,?,?,?,?, ?,?,?, ?,?,?, 'system',?)`,
		row.TenantID, "user", row.UserID, "consumption", row.ConsumeNo, entryType, row.ID,
		userRow.Available, subtractPoints(row.UserReserved, userActual), userAvailableAfter,
		userRow.Frozen, negatePoints(row.UserReserved), userFrozenAfter, reason).Error; err != nil {
		return err
	}
	if err := tx.Exec("UPDATE tenant SET available_points=?,frozen_points=? WHERE id=?", tenantAvailableAfter, tenantFrozenAfter, row.TenantID).Error; err != nil {
		return err
	}
	if err := tx.Exec("UPDATE user SET available_points=?,frozen_points=? WHERE tenant_id=? AND id=?", userAvailableAfter, userFrozenAfter, row.TenantID, row.UserID).Error; err != nil {
		return err
	}
	usage := in.Usage
	if len(usage) == 0 || !json.Valid(usage) {
		usage = json.RawMessage(`{}`)
	}
	if err := tx.Exec(`UPDATE consumption_log SET tenant_actual=?,user_actual=?,usage_snapshot=?,run_status=?,billing_status=?,
	 quantity=IF(?>0,?,quantity),finished_at=UTC_TIMESTAMP(6),
	 duration_ms=TIMESTAMPDIFF(MICROSECOND,created_at,UTC_TIMESTAMP(6)) DIV 1000 WHERE id=?`,
		tenantActual, userActual, usage, status, map[bool]string{true: "settled", false: "released"}[in.Success],
		in.Quantity, in.Quantity, row.ID).Error; err != nil {
		return err
	}
	var consumptions []struct {
		RunStatus     string
		BillingStatus string
		UserActual    string
	}
	if err := tx.WithContext(ctx).Table("consumption_log").Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("run_status,billing_status,user_actual").Where("tenant_id=? AND task_id=?", row.TenantID, row.TaskID).
		Order("id").Find(&consumptions).Error; err != nil {
		return err
	}
	allFinalized := true
	succeeded := 0
	failed := 0
	totalUserActual := "0"
	for _, item := range consumptions {
		if item.BillingStatus == "reserved" {
			allFinalized = false
			continue
		}
		if item.BillingStatus == "settled" && item.RunStatus == "success" {
			succeeded++
			totalUserActual = addPoints(totalUserActual, item.UserActual)
		} else {
			failed++
		}
	}
	if allFinalized {
		switch {
		case succeeded == 0:
			taskStatus = "failed"
		case failed > 0:
			taskStatus = "partial_success"
		default:
			taskStatus = "success"
		}
		updated := tx.Exec(`UPDATE ai_task SET status=?,progress=100,actual_points=?,finished_at=UTC_TIMESTAMP(6)
 WHERE tenant_id=? AND id=? AND status IN ('queued','running','retry_wait','unknown','dead')`, taskStatus, totalUserActual, row.TenantID, row.TaskID)
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected != 1 {
			return ErrSettlementConflict
		}
	}
	return tx.Exec(`INSERT INTO task_event (tenant_id,task_id,consumption_id,actor,event_type,detail)
 VALUES (?,?,?,'system',?,JSON_OBJECT('tenant_actual',?,'user_actual',?,'task_status',?))`,
		row.TenantID, row.TaskID, row.ID, status, tenantActual, userActual, map[bool]string{true: taskStatus, false: "running"}[allFinalized]).Error
}

func comparePoints(a, b string) int { return parsePoints(a).Cmp(parsePoints(b)) }
func parsePoints(value string) *big.Rat {
	r := new(big.Rat)
	if _, ok := r.SetString(value); !ok {
		return new(big.Rat)
	}
	return r
}
func addPoints(a, b string) string {
	return parsePoints(a).Add(parsePoints(a), parsePoints(b)).FloatString(0)
}
func subtractPoints(a, b string) string {
	return parsePoints(a).Sub(parsePoints(a), parsePoints(b)).FloatString(0)
}
func negatePoints(a string) string {
	v := parsePoints(a).Neg(parsePoints(a)).FloatString(0)
	if v == "-0" {
		return "0"
	}
	return v
}
