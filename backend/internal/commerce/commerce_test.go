package commerce_test

import (
	"errors"
	"math"
	"testing"

	"agiadmin/backend/internal/commerce"
)

func TestPointsConversion(t *testing.T) {
	// 1 currency unit = 100 points and = 100 cents, so 1 cent = 1 point.
	if p, err := commerce.PointsFromCents(300); err != nil || p != 300 {
		t.Fatalf("PointsFromCents(300) = %d, %v; want 300, nil", p, err)
	}
	if p, err := commerce.PointsFromCents(0); err != nil || p != 0 {
		t.Fatalf("PointsFromCents(0) = %d, %v; want 0, nil", p, err)
	}
	if c, err := commerce.CentsFromPoints(250); err != nil || c != 250 {
		t.Fatalf("CentsFromPoints(250) = %d, %v; want 250, nil", c, err)
	}
	if p, err := commerce.PointsFromCurrencyUnits(3); err != nil || p != 300 {
		t.Fatalf("PointsFromCurrencyUnits(3) = %d, %v; want 300, nil", p, err)
	}
	for _, err := range []error{
		errOf(commerce.PointsFromCents(-1)),
		errOf(commerce.CentsFromPoints(-1)),
		errOf(commerce.PointsFromCurrencyUnits(-1)),
	} {
		if !errors.Is(err, commerce.ErrInvalidInput) {
			t.Fatalf("negative conversion error = %v; want ErrInvalidInput", err)
		}
	}
	if _, err := commerce.PointsFromCurrencyUnits(math.MaxInt64); !errors.Is(err, commerce.ErrOverflow) {
		t.Fatalf("overflow conversion error = %v; want ErrOverflow", err)
	}
}

func errOf[T any](_ T, err error) error { return err }

func TestValidateCurrency(t *testing.T) {
	for _, ok := range []string{"CNY", "USD", "EUR"} {
		if err := commerce.ValidateCurrency(ok); err != nil {
			t.Fatalf("ValidateCurrency(%q) = %v; want nil", ok, err)
		}
	}
	for _, bad := range []string{"", "CN", "CNYY", "cny", "C1Y", "CN "} {
		if err := commerce.ValidateCurrency(bad); !errors.Is(err, commerce.ErrInvalidInput) {
			t.Fatalf("ValidateCurrency(%q) = %v; want ErrInvalidInput", bad, err)
		}
	}
}

func TestApplyRateHalfUp(t *testing.T) {
	cases := []struct {
		amount int64
		rate   commerce.BasisPoints
		want   int64
	}{
		{300, 300, 9}, // 3.00 at 3% = 0.09 (design-lock example)
		{100, 100, 1}, // 1.00 at 1% = 0.01 (design-lock example)
		{150, 100, 2}, // 1.5 rounds half-up to 2
		{149, 100, 1}, // 1.49 rounds down
		{50, 100, 1},  // 0.5 rounds half-up to 1
		{49, 100, 0},  // 0.49 rounds down to 0
		{0, 300, 0},   // zero amount
		{1000, 0, 0},  // zero rate
		{1000, 10000, 1000},
		{math.MaxInt64, 10000, math.MaxInt64}, // exact, no overflow
	}
	for _, tc := range cases {
		got, err := commerce.ApplyRate(tc.amount, tc.rate)
		if err != nil || got != tc.want {
			t.Fatalf("ApplyRate(%d, %d) = %d, %v; want %d, nil",
				tc.amount, tc.rate, got, err, tc.want)
		}
	}
	for _, tc := range []struct {
		amount int64
		rate   commerce.BasisPoints
	}{{-1, 100}, {100, -1}, {100, 10001}} {
		if _, err := commerce.ApplyRate(tc.amount, tc.rate); !errors.Is(err, commerce.ErrInvalidInput) {
			t.Fatalf("ApplyRate(%d, %d) error = %v; want ErrInvalidInput", tc.amount, tc.rate, err)
		}
	}
}
