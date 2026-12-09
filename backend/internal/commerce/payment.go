package commerce

// PaymentInput describes one user payment into the tenant's own merchant
// account (tenant self-collection; the platform never takes the money).
type PaymentInput struct {
	// Currency is the nominal currency of Gross, e.g. "CNY" or "USD".
	// Points are credited by nominal amount with no FX conversion.
	Currency string
	// Gross is the total amount the user paid, in cents. Channel fee and
	// both commission levels are all computed on this gross amount.
	Gross Cents
	// ChannelRate is the payment channel's fee rate on Gross.
	ChannelRate BasisPoints
	// Level1Rate / Level2Rate are the distribution commission rates on
	// Gross. Distribution is capped at two levels.
	Level1Rate BasisPoints
	Level2Rate BasisPoints
	// HasLevel1 / HasLevel2 say whether a promoter exists at that level.
	// A level without a promoter earns nothing, whatever rate is set.
	// HasLevel2 without HasLevel1 is rejected: the chain is broken.
	HasLevel1 bool
	HasLevel2 bool
}

// PaymentBreakdown is the full split of one payment. Every component is
// rounded half-up to the nearest cent independently, and Net is the
// residual, so ChannelFee + Level1Commission + Level2Commission + Net
// always equals Gross exactly.
//
// Commissions are also expressed in points: at 1 unit = 100 points,
// 1 cent of commission is exactly 1 point, so the point fields equal the
// cent fields numerically. Both are carried so ledger code never has to
// re-derive the conversion.
type PaymentBreakdown struct {
	Currency string
	Gross    Cents
	// PointsCredited is what the paying user receives: Gross converted at
	// 1 cent = 1 point. Fees and commissions do not reduce it; they are
	// borne by the tenant out of the gross receipt.
	PointsCredited   Points
	ChannelFee       Cents
	Level1Commission Cents
	Level2Commission Cents
	// TotalCommission = Level1Commission + Level2Commission.
	TotalCommission        Cents
	Level1CommissionPoints Points
	Level2CommissionPoints Points
	TotalCommissionPoints  Points
	// Net is what remains for the tenant after channel fee and
	// commissions: Gross - ChannelFee - TotalCommission.
	Net Cents
}

// SplitPayment computes the channel fee and two-level commissions for one
// payment, all on the gross paid amount.
//
// Example from the design lock: gross 300 cents (3.00), channel rate
// 300 bp (3%) -> channel fee 9 cents (0.09). Gross 100 cents, commission
// rate 100 bp (1%) -> commission 1 cent (0.01).
//
// The combined channel + commission rates must not exceed 100%. On very
// small gross amounts, independent half-up rounding can still push the
// rounded deductions one cent over the gross; the excess is trimmed from
// level-2 commission first, then level-1, then the channel fee (the fee
// is what the channel actually took, so it is trimmed last), keeping Net
// non-negative and the split conservative.
func SplitPayment(in PaymentInput) (PaymentBreakdown, error) {
	if err := ValidateCurrency(in.Currency); err != nil {
		return PaymentBreakdown{}, err
	}
	if in.Gross <= 0 {
		return PaymentBreakdown{}, invalidf("gross must be positive: %d", int64(in.Gross))
	}
	for _, rate := range []BasisPoints{in.ChannelRate, in.Level1Rate, in.Level2Rate} {
		if err := ValidateRate(rate); err != nil {
			return PaymentBreakdown{}, err
		}
	}
	if in.HasLevel2 && !in.HasLevel1 {
		return PaymentBreakdown{}, invalidf("level-2 promoter without level-1 promoter")
	}
	effective := int64(in.ChannelRate)
	if in.HasLevel1 {
		effective += int64(in.Level1Rate)
	}
	if in.HasLevel2 {
		effective += int64(in.Level2Rate)
	}
	if effective > BasisPointsPerWhole {
		return PaymentBreakdown{}, invalidf(
			"channel + commission rates %d bp exceed 100%%", effective)
	}

	fee, err := ApplyRate(int64(in.Gross), in.ChannelRate)
	if err != nil {
		return PaymentBreakdown{}, err
	}
	var l1, l2 int64
	if in.HasLevel1 {
		if l1, err = ApplyRate(int64(in.Gross), in.Level1Rate); err != nil {
			return PaymentBreakdown{}, err
		}
	}
	if in.HasLevel2 {
		if l2, err = ApplyRate(int64(in.Gross), in.Level2Rate); err != nil {
			return PaymentBreakdown{}, err
		}
	}
	if excess := fee + l1 + l2 - int64(in.Gross); excess > 0 {
		trim := func(v *int64) {
			cut := min(excess, *v)
			*v -= cut
			excess -= cut
		}
		trim(&l2)
		trim(&l1)
		trim(&fee)
	}
	points, err := PointsFromCents(in.Gross)
	if err != nil {
		return PaymentBreakdown{}, err
	}
	return PaymentBreakdown{
		Currency:               in.Currency,
		Gross:                  in.Gross,
		PointsCredited:         points,
		ChannelFee:             Cents(fee),
		Level1Commission:       Cents(l1),
		Level2Commission:       Cents(l2),
		TotalCommission:        Cents(l1 + l2),
		Level1CommissionPoints: Points(l1),
		Level2CommissionPoints: Points(l2),
		TotalCommissionPoints:  Points(l1 + l2),
		Net:                    in.Gross - Cents(fee) - Cents(l1) - Cents(l2),
	}, nil
}
