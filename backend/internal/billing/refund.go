package billing

import (
	"context"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ManualRefund describes money that staff have already returned outside the platform.
type ManualRefund struct {
	RefundNo      string `json:"refund_no"`
	ReceiptID     int64  `json:"receipt_id"`
	AmountMinor   int64  `json:"amount_minor"`
	PayerRef      string `json:"payer_ref"`
	ProofRef      string `json:"proof_ref"`
	Ban           bool   `json:"ban"`
	FinishPending bool   `json:"finish_pending"`
}

type RefundResult struct {
	RefundNo      string `json:"refund_no"`
	AccountAction string `json:"account_action"`
}

func RecordRefund(ctx context.Context, db *gorm.DB, tenantID, adminID int64, adminType string, in ManualRefund) (RefundResult, error) {
	in.RefundNo = strings.TrimSpace(in.RefundNo)
	in.PayerRef = strings.TrimSpace(in.PayerRef)
	in.ProofRef = strings.TrimSpace(in.ProofRef)
	if tenantID <= 0 || in.ReceiptID <= 0 || in.AmountMinor <= 0 || in.RefundNo == "" || len(in.RefundNo) > 64 || in.PayerRef == "" || utf8.RuneCountInString(in.PayerRef) > 96 || in.ProofRef == "" || utf8.RuneCountInString(in.ProofRef) > 160 {
		return RefundResult{}, ErrInput
	}
	result := RefundResult{RefundNo: in.RefundNo, AccountAction: "pending"}
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Serialize all refunds on this receipt before checking its remaining refundable cash.
		var receipt struct {
			PaidMinor int64
			IntentID  int64
		}
		if err := tx.Table("payment_receipt").Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id=? AND id=?", tenantID, in.ReceiptID).Take(&receipt).Error; err != nil {
			return err
		}
		var buyer struct{ UserID int64 }
		lookup := tx.Raw(`SELECT COALESCE(r.user_id,m.user_id) AS user_id FROM payment_intent i
 LEFT JOIN recharge_order r ON i.order_type='recharge' AND r.tenant_id=i.tenant_id AND r.order_no=i.order_no AND r.receipt_id=?
 LEFT JOIN membership_order m ON i.order_type='membership' AND m.tenant_id=i.tenant_id AND m.order_no=i.order_no AND m.receipt_id=?
 WHERE i.id=? AND i.tenant_id=? AND (r.user_id IS NOT NULL OR m.user_id IS NOT NULL)`, in.ReceiptID, in.ReceiptID, receipt.IntentID, tenantID).Scan(&buyer)
		if lookup.Error != nil {
			return lookup.Error
		}
		if buyer.UserID == 0 {
			return gorm.ErrRecordNotFound
		}
		var previous struct {
			ReceiptID, AmountMinor                            int64
			OfflineAccountRef, OfflineProofRef, AccountAction string
			BanRequested                                      bool
		}
		prior := tx.Table("payment_refund").Where("tenant_id=? AND refund_no=?", tenantID, in.RefundNo).Limit(1).Find(&previous)
		if prior.Error != nil {
			return prior.Error
		}
		if prior.RowsAffected != 0 {
			if previous.ReceiptID != in.ReceiptID || previous.AmountMinor != in.AmountMinor || previous.OfflineAccountRef != in.PayerRef || previous.OfflineProofRef != in.ProofRef || previous.BanRequested != in.Ban || previous.AccountAction == "" {
				return ErrConflict
			}
			result.AccountAction = previous.AccountAction
			if result.AccountAction == "done" || !in.FinishPending {
				return nil
			}
		} else {
			if in.FinishPending {
				return ErrConflict
			}
			var used int64
			if err := tx.Raw("SELECT COALESCE(SUM(amount_minor),0) FROM payment_refund WHERE tenant_id=? AND receipt_id=? AND state NOT IN ('failed','cancelled','rejected')", tenantID, in.ReceiptID).Scan(&used).Error; err != nil {
				return err
			}
			if in.AmountMinor > receipt.PaidMinor-used {
				return ErrConflict
			}
			if err := tx.Exec(`INSERT INTO payment_refund
 (tenant_id,refund_no,receipt_id,source,amount_minor,state,offline_account_ref,offline_proof_ref,approved_by,operator_type,ban_requested,account_action,succeeded_at)
 VALUES (?,?,?,'offline',?,'success',?,?,?,?,?,'pending',UTC_TIMESTAMP(6))`, tenantID, in.RefundNo, in.ReceiptID, in.AmountMinor, in.PayerRef, in.ProofRef, adminID, adminType, in.Ban).Error; err != nil {
				return err
			}
		}
		var account struct{ HasFrozen bool }
		row := tx.Raw("SELECT frozen_points > 0 AS has_frozen FROM user WHERE tenant_id=? AND id=? FOR UPDATE", tenantID, buyer.UserID).Scan(&account)
		if row.Error != nil {
			return row.Error
		}
		if row.RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
		if in.Ban {
			if err := tx.Exec("UPDATE user SET status='disabled' WHERE tenant_id=? AND id=?", tenantID, buyer.UserID).Error; err != nil {
				return err
			}
			if err := tx.Exec("UPDATE auth_session SET revoked_at=UTC_TIMESTAMP(6) WHERE principal_type='user' AND tenant_id=? AND principal_id=? AND revoked_at IS NULL", tenantID, buyer.UserID).Error; err != nil {
				return err
			}
		}
		if account.HasFrozen {
			return nil
		}
		// Use the locked DECIMAL value directly, including a zero or negative balance.
		if err := tx.Exec(`INSERT INTO point_log (tenant_id,account_type,account_id,source_type,source_no,entry_type,
 available_before,available_delta,available_after,frozen_before,frozen_delta,frozen_after,actor_type,actor_id,reason)
 SELECT tenant_id,'user',id,'manual_refund',?,'clear',available_points,-available_points,0,0,0,0,?,?,'人工退款后清零'
 FROM user WHERE tenant_id=? AND id=?`, in.RefundNo, adminType, adminID, tenantID, buyer.UserID).Error; err != nil {
			return err
		}
		if err := tx.Exec("UPDATE user SET available_points=0 WHERE tenant_id=? AND id=?", tenantID, buyer.UserID).Error; err != nil {
			return err
		}
		result.AccountAction = "done"
		return tx.Exec("UPDATE payment_refund SET account_action='done',account_closed_at=UTC_TIMESTAMP(6) WHERE tenant_id=? AND refund_no=?", tenantID, in.RefundNo).Error
	})
	return result, err
}
