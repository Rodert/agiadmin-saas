package commerce

import "strings"

// Financial adjustments are the internal ledger for everything that is
// not a normal payment or consumption: there is no system refund flow,
// so manual refunds, channel reversals and bookkeeping corrections are
// recorded here by an operator, with a reason and a source reference.
// Every adjustment must be attributable and auditable.

// AdjustmentType classifies a financial adjustment.
type AdjustmentType string

const (
	// AdjustmentManualRefund records an offline refund handled by
	// customer service (clawing back points and/or payable). Negative.
	AdjustmentManualRefund AdjustmentType = "manual_refund"
	// AdjustmentChannelReversal records a payment channel clawing back a
	// settled payment. Negative.
	AdjustmentChannelReversal AdjustmentType = "channel_reversal"
	// AdjustmentErrorCorrection fixes a wrong entry. Either sign.
	AdjustmentErrorCorrection AdjustmentType = "error_correction"
	// AdjustmentManualPointsGrant is an operator granting points to a
	// user or to a tenant's supply balance. Positive, points targets.
	AdjustmentManualPointsGrant AdjustmentType = "manual_points_grant"
	// AdjustmentManualPointsDeduction is an operator deducting points;
	// it may drive a user balance negative. Negative, points targets.
	AdjustmentManualPointsDeduction AdjustmentType = "manual_points_deduction"
	// AdjustmentSupplyProcurementCredit credits tenant supply points
	// after the tenant pays the platform (corporate transfer, credited
	// manually). Positive, tenant supply target only.
	AdjustmentSupplyProcurementCredit AdjustmentType = "supply_procurement_credit"
	// AdjustmentCommissionAdjustment corrects a promoter's commission
	// payable (e.g. reversing commission after an offline refund).
	// Either sign, commission payable target only.
	AdjustmentCommissionAdjustment AdjustmentType = "commission_adjustment"
)

// Valid reports whether t is a known adjustment type.
func (t AdjustmentType) Valid() bool {
	switch t {
	case AdjustmentManualRefund, AdjustmentChannelReversal, AdjustmentErrorCorrection,
		AdjustmentManualPointsGrant, AdjustmentManualPointsDeduction,
		AdjustmentSupplyProcurementCredit, AdjustmentCommissionAdjustment:
		return true
	}
	return false
}

// AdjustmentTarget is the balance an adjustment moves. The unit of Delta
// depends on the target: points for the two points targets, cents for
// cash and commission payable.
type AdjustmentTarget string

const (
	TargetUserPoints        AdjustmentTarget = "user_points"
	TargetTenantSupply      AdjustmentTarget = "tenant_supply"
	TargetCash              AdjustmentTarget = "cash"
	TargetCommissionPayable AdjustmentTarget = "commission_payable"
)

// Valid reports whether t is a known adjustment target.
func (t AdjustmentTarget) Valid() bool {
	switch t {
	case TargetUserPoints, TargetTenantSupply, TargetCash, TargetCommissionPayable:
		return true
	}
	return false
}

// IsPoints reports whether the target is denominated in points (true) or
// in cents of Currency (false).
func (t AdjustmentTarget) IsPoints() bool {
	return t == TargetUserPoints || t == TargetTenantSupply
}

// FinancialAdjustment is one operator-entered ledger correction.
type FinancialAdjustment struct {
	Type   AdjustmentType
	Target AdjustmentTarget
	// Delta is the signed change to the target balance: points for
	// points targets, cents for cash/commission targets. Never zero.
	Delta int64
	// Currency is required for cash/commission targets and must be empty
	// for points targets (points are nominal across currencies and the
	// originating currency belongs in SourceRef/Reason if relevant).
	Currency string
	// Reason is a human-readable justification; always required.
	Reason string
	// OperatorID identifies the admin performing the adjustment.
	OperatorID int64
	// SourceRef ties the adjustment to its origin: payment order,
	// transfer voucher, support ticket, original ledger entry, ...
	SourceRef string
}

// Validate enforces type/target compatibility, sign rules and audit
// fields. It does not check balance sufficiency: deductions and refunds
// may legitimately drive a balance negative, which the caller records.
func (a FinancialAdjustment) Validate() error {
	if !a.Type.Valid() {
		return invalidf("unknown adjustment type %q", string(a.Type))
	}
	if !a.Target.Valid() {
		return invalidf("unknown adjustment target %q", string(a.Target))
	}
	if a.Delta == 0 {
		return invalidf("adjustment delta must not be zero")
	}
	if strings.TrimSpace(a.Reason) == "" {
		return invalidf("adjustment reason is required")
	}
	if a.OperatorID <= 0 {
		return invalidf("adjustment operator ID must be positive: %d", a.OperatorID)
	}
	if strings.TrimSpace(a.SourceRef) == "" {
		return invalidf("adjustment source reference is required")
	}
	if a.Target.IsPoints() {
		if a.Currency != "" {
			return invalidf("points adjustment must not carry a currency: %q", a.Currency)
		}
	} else if err := ValidateCurrency(a.Currency); err != nil {
		return err
	}

	positive := a.Delta > 0
	switch a.Type {
	case AdjustmentManualRefund, AdjustmentChannelReversal:
		if positive {
			return invalidf("%s delta must be negative: %d", a.Type, a.Delta)
		}
	case AdjustmentManualPointsGrant:
		if !a.Target.IsPoints() {
			return invalidf("%s requires a points target, got %s", a.Type, a.Target)
		}
		if !positive {
			return invalidf("%s delta must be positive: %d", a.Type, a.Delta)
		}
	case AdjustmentManualPointsDeduction:
		if !a.Target.IsPoints() {
			return invalidf("%s requires a points target, got %s", a.Type, a.Target)
		}
		if positive {
			return invalidf("%s delta must be negative: %d", a.Type, a.Delta)
		}
	case AdjustmentSupplyProcurementCredit:
		if a.Target != TargetTenantSupply {
			return invalidf("%s requires target %s, got %s", a.Type, TargetTenantSupply, a.Target)
		}
		if !positive {
			return invalidf("%s delta must be positive: %d", a.Type, a.Delta)
		}
	case AdjustmentCommissionAdjustment:
		if a.Target != TargetCommissionPayable {
			return invalidf("%s requires target %s, got %s", a.Type, TargetCommissionPayable, a.Target)
		}
	case AdjustmentErrorCorrection:
		// Either sign, any target.
	}
	return nil
}
