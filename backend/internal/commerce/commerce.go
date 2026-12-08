// Package commerce holds the pure money/points domain rules of the
// platform. It has no database, network or framework dependency: callers
// load state, call these functions, and persist the returned amounts with
// their own ledger rows.
//
// Locked rules (docs/design-lock-checklist.md):
//
//   - 1 currency unit = 100 points, by nominal amount, no FX conversion.
//     Different currencies are accounted separately by the caller.
//   - All money is integer cents and all points are integers. No float
//     ever enters a calculation.
//   - Channel fees and distribution commissions are computed on the gross
//     amount the user paid, never on a net-of-fee amount.
//   - Distribution is capped at two levels and is borne by the tenant.
//   - Image generation is charged per delivered image; chat is charged
//     from upstream-reported usage.
//   - A tenant may not over-issue points: when its supply points do not
//     cover a request, the request fails and no user points are deducted.
//
// Rounding rule, applied uniformly: every derived amount is rounded
// half-up (0.5 rounds away from zero; all inputs here are non-negative)
// to the nearest cent/point, each component independently. Residuals are
// then derived by subtraction (e.g. net = gross - fee - commissions), so
// the components always sum back to the gross amount exactly.
package commerce

import (
	"errors"
	"fmt"
	"math"
	"math/big"
)

// PointsPerCurrencyUnit is the platform-wide conversion: 1 unit = 100 points.
const PointsPerCurrencyUnit = 100

// CentsPerCurrencyUnit is the minor-unit scale for money amounts.
const CentsPerCurrencyUnit = 100

// BasisPointsPerWhole is the rate scale: 100% = 10000, 1% = 100, 3% = 300.
const BasisPointsPerWhole = 10000

var (
	// ErrInvalidInput marks any rejected argument (negative amount, bad
	// rate, malformed code, inconsistent state, ...).
	ErrInvalidInput = errors.New("commerce: invalid input")
	// ErrOverflow marks a result that does not fit in int64.
	ErrOverflow = errors.New("commerce: amount overflow")
	// ErrInvalidTransition marks a state-machine event that is not allowed
	// from the current state.
	ErrInvalidTransition = errors.New("commerce: invalid state transition")
	// ErrInsufficientSupply marks a supply-coverage failure. The caller
	// must fail the request without deducting user points.
	ErrInsufficientSupply = errors.New("commerce: insufficient supply points")
)

// Cents is an amount of money in integer minor units (1/100 currency unit).
type Cents int64

// Points is an amount of platform points. 1 currency unit = 100 points,
// so 1 cent converts to exactly 1 point.
type Points int64

// BasisPoints is a rate: 100 = 1%, 300 = 3%, 10000 = 100%.
type BasisPoints int64

func invalidf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidInput, fmt.Sprintf(format, args...))
}

// ValidateCurrency checks an ISO-4217-style code: exactly three upper-case
// ASCII letters. Amounts in different currencies must never be mixed; the
// caller keeps a separate ledger per currency.
func ValidateCurrency(currency string) error {
	if len(currency) != 3 {
		return invalidf("currency %q must be a 3-letter code", currency)
	}
	for i := 0; i < len(currency); i++ {
		if currency[i] < 'A' || currency[i] > 'Z' {
			return invalidf("currency %q must be upper-case letters", currency)
		}
	}
	return nil
}

// PointsFromCents converts a paid amount to points at 1 unit = 100 points.
// Because 1 unit is also 100 cents, the conversion is 1 cent = 1 point and
// is exact for every integer amount. Negative amounts are rejected;
// reversals go through FinancialAdjustment, not conversion.
func PointsFromCents(c Cents) (Points, error) {
	if c < 0 {
		return 0, invalidf("cents must not be negative: %d", int64(c))
	}
	return Points(c), nil
}

// CentsFromPoints is the inverse of PointsFromCents (1 point = 1 cent
// nominally). It states the nominal value only; it does not imply points
// are redeemable for cash.
func CentsFromPoints(p Points) (Cents, error) {
	if p < 0 {
		return 0, invalidf("points must not be negative: %d", int64(p))
	}
	return Cents(p), nil
}

// PointsFromCurrencyUnits converts whole currency units to points
// (units * 100), rejecting negatives and overflow.
func PointsFromCurrencyUnits(units int64) (Points, error) {
	if units < 0 {
		return 0, invalidf("currency units must not be negative: %d", units)
	}
	if units > math.MaxInt64/PointsPerCurrencyUnit {
		return 0, ErrOverflow
	}
	return Points(units * PointsPerCurrencyUnit), nil
}

// ValidateRate checks a single rate is within [0, 100%].
func ValidateRate(rate BasisPoints) error {
	if rate < 0 || rate > BasisPointsPerWhole {
		return invalidf("rate %d bp outside [0, %d]", int64(rate), BasisPointsPerWhole)
	}
	return nil
}

// ApplyRate returns round-half-up(amount * rate / 10000). Amount and rate
// must be non-negative and rate at most 100%. The multiplication is exact
// (big.Int), so no amount that fits in int64 can overflow mid-calculation.
func ApplyRate(amount int64, rate BasisPoints) (int64, error) {
	if amount < 0 {
		return 0, invalidf("amount must not be negative: %d", amount)
	}
	if err := ValidateRate(rate); err != nil {
		return 0, err
	}
	return mulDivHalfUp(amount, int64(rate), BasisPointsPerWhole)
}

// mulDivHalfUp computes round-half-up(a*b/div) exactly for a, b >= 0 and
// div > 0, reporting ErrOverflow when the result exceeds int64.
func mulDivHalfUp(a, b, div int64) (int64, error) {
	num := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	// Half-up: add div/2 before truncating division. div is always even
	// here (10000 or 1_000_000), so this is exact half-up.
	num.Add(num, big.NewInt(div/2))
	num.Quo(num, big.NewInt(div))
	if !num.IsInt64() {
		return 0, ErrOverflow
	}
	return num.Int64(), nil
}

// mulChecked multiplies two non-negative int64s, reporting overflow.
func mulChecked(a, b int64) (int64, error) {
	if a < 0 || b < 0 {
		return 0, invalidf("multiplicands must not be negative: %d, %d", a, b)
	}
	if a != 0 && b > math.MaxInt64/a {
		return 0, ErrOverflow
	}
	return a * b, nil
}
