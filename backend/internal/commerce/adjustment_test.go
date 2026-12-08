package commerce_test

import (
	"errors"
	"testing"

	"agiadmin/backend/internal/commerce"
)

func validAdjustment() commerce.FinancialAdjustment {
	return commerce.FinancialAdjustment{
		Type: commerce.AdjustmentErrorCorrection, Target: commerce.TargetUserPoints,
		Delta: -50, Reason: "duplicate credit", OperatorID: 1, SourceRef: "ticket-1",
	}
}

func TestAdjustmentValidCombinations(t *testing.T) {
	cases := []commerce.FinancialAdjustment{
		{Type: commerce.AdjustmentManualRefund, Target: commerce.TargetUserPoints, Delta: -1000},
		{Type: commerce.AdjustmentManualRefund, Target: commerce.TargetCash, Delta: -1000, Currency: "CNY"},
		{Type: commerce.AdjustmentChannelReversal, Target: commerce.TargetCash, Delta: -1000, Currency: "USD"},
		{Type: commerce.AdjustmentErrorCorrection, Target: commerce.TargetTenantSupply, Delta: 5},
		{Type: commerce.AdjustmentErrorCorrection, Target: commerce.TargetCommissionPayable, Delta: -5, Currency: "CNY"},
		{Type: commerce.AdjustmentManualPointsGrant, Target: commerce.TargetUserPoints, Delta: 100},
		{Type: commerce.AdjustmentManualPointsGrant, Target: commerce.TargetTenantSupply, Delta: 100},
		{Type: commerce.AdjustmentManualPointsDeduction, Target: commerce.TargetUserPoints, Delta: -100},
		{Type: commerce.AdjustmentSupplyProcurementCredit, Target: commerce.TargetTenantSupply, Delta: 100000},
		{Type: commerce.AdjustmentCommissionAdjustment, Target: commerce.TargetCommissionPayable, Delta: 100, Currency: "CNY"},
		{Type: commerce.AdjustmentCommissionAdjustment, Target: commerce.TargetCommissionPayable, Delta: -100, Currency: "CNY"},
	}
	for _, adj := range cases {
		adj.Reason, adj.OperatorID, adj.SourceRef = "reason", 1, "ref-1"
		if err := adj.Validate(); err != nil {
			t.Fatalf("adjustment %+v = %v; want nil", adj, err)
		}
		if !adj.Type.Valid() || !adj.Target.Valid() {
			t.Fatalf("adjustment %+v type/target should be valid", adj)
		}
	}
}

func TestAdjustmentRejects(t *testing.T) {
	mutate := func(f func(*commerce.FinancialAdjustment)) commerce.FinancialAdjustment {
		adj := validAdjustment()
		f(&adj)
		return adj
	}
	cases := map[string]commerce.FinancialAdjustment{
		"unknown type":   mutate(func(a *commerce.FinancialAdjustment) { a.Type = "bogus" }),
		"unknown target": mutate(func(a *commerce.FinancialAdjustment) { a.Target = "bogus" }),
		"zero delta":     mutate(func(a *commerce.FinancialAdjustment) { a.Delta = 0 }),
		"missing reason": mutate(func(a *commerce.FinancialAdjustment) { a.Reason = "  " }),
		"missing operator": mutate(func(a *commerce.FinancialAdjustment) {
			a.OperatorID = 0
		}),
		"missing source": mutate(func(a *commerce.FinancialAdjustment) { a.SourceRef = "" }),
		"currency on points": mutate(func(a *commerce.FinancialAdjustment) {
			a.Currency = "CNY"
		}),
		"cash without currency": mutate(func(a *commerce.FinancialAdjustment) {
			a.Target = commerce.TargetCash
		}),
		"cash bad currency": mutate(func(a *commerce.FinancialAdjustment) {
			a.Target, a.Currency = commerce.TargetCash, "cny"
		}),
		"positive refund": mutate(func(a *commerce.FinancialAdjustment) {
			a.Type, a.Delta = commerce.AdjustmentManualRefund, 100
		}),
		"positive channel reversal": mutate(func(a *commerce.FinancialAdjustment) {
			a.Type, a.Target, a.Delta, a.Currency =
				commerce.AdjustmentChannelReversal, commerce.TargetCash, 100, "CNY"
		}),
		"grant on cash": mutate(func(a *commerce.FinancialAdjustment) {
			a.Type, a.Target, a.Delta, a.Currency =
				commerce.AdjustmentManualPointsGrant, commerce.TargetCash, 100, "CNY"
		}),
		"negative grant": mutate(func(a *commerce.FinancialAdjustment) {
			a.Type = commerce.AdjustmentManualPointsGrant // Delta stays -50
		}),
		"positive deduction": mutate(func(a *commerce.FinancialAdjustment) {
			a.Type, a.Delta = commerce.AdjustmentManualPointsDeduction, 50
		}),
		"supply credit to user": mutate(func(a *commerce.FinancialAdjustment) {
			a.Type, a.Delta = commerce.AdjustmentSupplyProcurementCredit, 100
		}),
		"negative supply credit": mutate(func(a *commerce.FinancialAdjustment) {
			a.Type, a.Target = commerce.AdjustmentSupplyProcurementCredit, commerce.TargetTenantSupply
		}),
		"commission adj on points": mutate(func(a *commerce.FinancialAdjustment) {
			a.Type = commerce.AdjustmentCommissionAdjustment
		}),
	}
	for name, adj := range cases {
		if err := adj.Validate(); !errors.Is(err, commerce.ErrInvalidInput) {
			t.Fatalf("%s: error = %v; want ErrInvalidInput", name, err)
		}
	}
}

func TestAdjustmentTargetUnits(t *testing.T) {
	if !commerce.TargetUserPoints.IsPoints() || !commerce.TargetTenantSupply.IsPoints() {
		t.Fatal("points targets must report IsPoints")
	}
	if commerce.TargetCash.IsPoints() || commerce.TargetCommissionPayable.IsPoints() {
		t.Fatal("cents targets must not report IsPoints")
	}
}
