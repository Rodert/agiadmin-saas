package commerce_test

import (
	"errors"
	"testing"

	"agiadmin/backend/internal/commerce"
)

func TestSplitPaymentOnGross(t *testing.T) {
	// Gross 3.00, channel 3%, L1 10%, L2 5%: every component is computed
	// on the gross 300, not on any net-of-fee amount.
	got, err := commerce.SplitPayment(commerce.PaymentInput{
		Currency: "CNY", Gross: 300,
		ChannelRate: 300, Level1Rate: 1000, Level2Rate: 500,
		HasLevel1: true, HasLevel2: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := commerce.PaymentBreakdown{
		Currency: "CNY", Gross: 300, PointsCredited: 300,
		ChannelFee: 9, Level1Commission: 30, Level2Commission: 15,
		TotalCommission:        45,
		Level1CommissionPoints: 30, Level2CommissionPoints: 15, TotalCommissionPoints: 45,
		Net: 246,
	}
	if got != want {
		t.Fatalf("SplitPayment = %+v; want %+v", got, want)
	}
	if got.ChannelFee+got.TotalCommission+got.Net != got.Gross {
		t.Fatalf("split does not conserve gross: %+v", got)
	}
}

func TestSplitPaymentNoPromoter(t *testing.T) {
	got, err := commerce.SplitPayment(commerce.PaymentInput{
		Currency: "USD", Gross: 1000, ChannelRate: 300,
		Level1Rate: 1000, Level2Rate: 500, // rates set but nobody earns them
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.TotalCommission != 0 || got.ChannelFee != 30 || got.Net != 970 || got.PointsCredited != 1000 {
		t.Fatalf("SplitPayment no promoter = %+v", got)
	}
}

func TestSplitPaymentLevel1OnlyAndRounding(t *testing.T) {
	// Gross 1.50, channel 1% -> 1.5 -> 2 (half-up); L1 1% -> 2; net residual.
	got, err := commerce.SplitPayment(commerce.PaymentInput{
		Currency: "CNY", Gross: 150, ChannelRate: 100,
		Level1Rate: 100, Level2Rate: 100, HasLevel1: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.ChannelFee != 2 || got.Level1Commission != 2 || got.Level2Commission != 0 || got.Net != 146 {
		t.Fatalf("SplitPayment rounding = %+v", got)
	}
}

func TestSplitPaymentRoundingExcessTrimmedFromCommission(t *testing.T) {
	// Gross 3, channel 50% -> 2, L1 50% -> 2: rounded deductions exceed
	// gross by 1, trimmed from commission so net is 0, never negative.
	got, err := commerce.SplitPayment(commerce.PaymentInput{
		Currency: "CNY", Gross: 3, ChannelRate: 5000,
		Level1Rate: 5000, HasLevel1: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.ChannelFee != 2 || got.Level1Commission != 1 || got.Net != 0 {
		t.Fatalf("SplitPayment excess trim = %+v", got)
	}
}

func TestSplitPaymentRejects(t *testing.T) {
	cases := map[string]commerce.PaymentInput{
		"bad currency":      {Currency: "cny", Gross: 100},
		"zero gross":        {Currency: "CNY", Gross: 0},
		"negative gross":    {Currency: "CNY", Gross: -100},
		"rate over 100%":    {Currency: "CNY", Gross: 100, ChannelRate: 10001},
		"negative rate":     {Currency: "CNY", Gross: 100, Level1Rate: -1, HasLevel1: true},
		"l2 without l1":     {Currency: "CNY", Gross: 100, Level2Rate: 100, HasLevel2: true},
		"rates exceed 100%": {Currency: "CNY", Gross: 100, ChannelRate: 6000, Level1Rate: 5000, HasLevel1: true},
	}
	for name, in := range cases {
		if _, err := commerce.SplitPayment(in); !errors.Is(err, commerce.ErrInvalidInput) {
			t.Fatalf("%s: error = %v; want ErrInvalidInput", name, err)
		}
	}
}
