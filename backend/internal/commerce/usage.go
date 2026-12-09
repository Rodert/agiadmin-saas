package commerce

import (
	"fmt"
	"math/big"
)

// --- Image generation: charged per delivered image -----------------------

// ImageQuote is the pre-flight freeze for an image request: the user's
// retail points and the tenant's supply points are both reserved for the
// full requested count, then settled down to what was delivered.
type ImageQuote struct {
	Requested      int
	RetailPerImage Points // tenant-configured retail price
	SupplyPerImage Points // platform-configured supply (wholesale) price
	// RetailFreeze is held from the user's balance before generation.
	RetailFreeze Points
	// SupplyRequired is what the tenant's supply balance must cover.
	SupplyRequired Points
}

// QuoteImage computes the freeze amounts for requesting count images.
// Prices may be zero (free tier); count must be positive.
func QuoteImage(count int, retailPerImage, supplyPerImage Points) (ImageQuote, error) {
	if count <= 0 {
		return ImageQuote{}, invalidf("image count must be positive: %d", count)
	}
	if retailPerImage < 0 || supplyPerImage < 0 {
		return ImageQuote{}, invalidf("image prices must not be negative: retail %d, supply %d",
			int64(retailPerImage), int64(supplyPerImage))
	}
	retail, err := mulChecked(int64(count), int64(retailPerImage))
	if err != nil {
		return ImageQuote{}, err
	}
	supply, err := mulChecked(int64(count), int64(supplyPerImage))
	if err != nil {
		return ImageQuote{}, err
	}
	return ImageQuote{
		Requested:      count,
		RetailPerImage: retailPerImage,
		SupplyPerImage: supplyPerImage,
		RetailFreeze:   Points(retail),
		SupplyRequired: Points(supply),
	}, nil
}

// ImageSettlement is the final charge after delivery. Only delivered
// images are charged; the undelivered part of both freezes is released.
type ImageSettlement struct {
	Requested int
	Delivered int
	// RetailCharged is deducted from the user; RetailReleased returns to
	// the user's available balance. Charged + Released = RetailFreeze.
	RetailCharged  Points
	RetailReleased Points
	// SupplyConsumed is deducted from the tenant's supply balance;
	// SupplyReleased returns to it.
	SupplyConsumed Points
	SupplyReleased Points
}

// SettleImage settles a quote against the delivered count. Delivered may
// be zero (full release, no charge) but never exceeds requested.
func SettleImage(quote ImageQuote, delivered int) (ImageSettlement, error) {
	if quote.Requested <= 0 {
		return ImageSettlement{}, invalidf("quote requested must be positive: %d", quote.Requested)
	}
	if delivered < 0 || delivered > quote.Requested {
		return ImageSettlement{}, invalidf("delivered %d outside [0, %d]", delivered, quote.Requested)
	}
	// Re-derive the freeze so a hand-built inconsistent quote is caught
	// instead of producing a negative release.
	fresh, err := QuoteImage(quote.Requested, quote.RetailPerImage, quote.SupplyPerImage)
	if err != nil {
		return ImageSettlement{}, err
	}
	if fresh.RetailFreeze != quote.RetailFreeze || fresh.SupplyRequired != quote.SupplyRequired {
		return ImageSettlement{}, invalidf("quote freeze amounts inconsistent with count and prices")
	}
	retailCharged, err := mulChecked(int64(delivered), int64(quote.RetailPerImage))
	if err != nil {
		return ImageSettlement{}, err
	}
	supplyConsumed, err := mulChecked(int64(delivered), int64(quote.SupplyPerImage))
	if err != nil {
		return ImageSettlement{}, err
	}
	return ImageSettlement{
		Requested:      quote.Requested,
		Delivered:      delivered,
		RetailCharged:  Points(retailCharged),
		RetailReleased: quote.RetailFreeze - Points(retailCharged),
		SupplyConsumed: Points(supplyConsumed),
		SupplyReleased: quote.SupplyRequired - Points(supplyConsumed),
	}, nil
}

// --- Chat: charged from upstream-reported usage --------------------------

// ChatUsage is one chat call's billable usage as reported by the upstream
// provider, normalised by the provider adapter so the five categories are
// mutually exclusive: if an upstream counts cached tokens inside input
// tokens, or thinking tokens inside output tokens, the adapter subtracts
// them before filling this struct. This package prices exactly the
// quantities it is given and never double-counts on its own.
type ChatUsage struct {
	InputTokens    int64 // non-cached input tokens
	OutputTokens   int64 // visible output tokens, excluding thinking
	CacheTokens    int64 // cached input tokens (cache reads)
	ThinkingTokens int64 // reasoning/thinking tokens
	ToolCalls      int64 // number of tool invocations
}

// TotalTokens is the sum of the four token categories (not tool calls).
func (u ChatUsage) TotalTokens() int64 {
	return u.InputTokens + u.OutputTokens + u.CacheTokens + u.ThinkingTokens
}

func (u ChatUsage) validate() error {
	for name, v := range map[string]int64{
		"input": u.InputTokens, "output": u.OutputTokens, "cache": u.CacheTokens,
		"thinking": u.ThinkingTokens, "tool calls": u.ToolCalls,
	} {
		if v < 0 {
			return invalidf("chat usage %s must not be negative: %d", name, v)
		}
	}
	return nil
}

// ChatPrices is a price table in points. Token prices are per 1,000,000
// tokens so sub-point per-token prices stay exact integers; the tool
// price is per invocation. The same struct serves retail pricing (user
// charge) and supply pricing (tenant supply consumption): call PriceChat
// once with each table.
type ChatPrices struct {
	InputPerMillion    Points
	OutputPerMillion   Points
	CachePerMillion    Points
	ThinkingPerMillion Points
	PerToolCall        Points
}

func (p ChatPrices) validate() error {
	for name, v := range map[string]Points{
		"input": p.InputPerMillion, "output": p.OutputPerMillion, "cache": p.CachePerMillion,
		"thinking": p.ThinkingPerMillion, "tool call": p.PerToolCall,
	} {
		if v < 0 {
			return invalidf("chat price %s must not be negative: %d", name, int64(v))
		}
	}
	return nil
}

// MicroPointsPerPoint is the exact-arithmetic scale for chat pricing:
// category subtotals are kept in micro-points (1 point = 1,000,000
// micro-points) so the audit trail shows the unrounded amount.
const MicroPointsPerPoint = 1_000_000

// ChatCharge is the priced result of one chat call. The per-category
// fields are exact micro-points; TotalPoints is the integer amount to
// deduct, rounded half-up from the exact total. A non-zero exact total
// always charges at least 1 point, so metered usage is never free by
// rounding; a zero exact total (no usage, or all prices zero) charges 0.
type ChatCharge struct {
	InputMicro    int64
	OutputMicro   int64
	CacheMicro    int64
	ThinkingMicro int64
	ToolMicro     int64
	TotalMicro    int64
	TotalPoints   Points
}

// PriceChat prices usage against a price table. Token subtotal in
// micro-points is tokens * pricePerMillion (exact: tokens/1e6 * price
// points = tokens*price micro-points). Tool subtotal is
// calls * perCall * 1e6 micro-points.
func PriceChat(usage ChatUsage, prices ChatPrices) (ChatCharge, error) {
	if err := usage.validate(); err != nil {
		return ChatCharge{}, err
	}
	if err := prices.validate(); err != nil {
		return ChatCharge{}, err
	}
	tokenMicro := func(tokens int64, perMillion Points) (*big.Int, error) {
		v := new(big.Int).Mul(big.NewInt(tokens), big.NewInt(int64(perMillion)))
		if !v.IsInt64() {
			return nil, ErrOverflow
		}
		return v, nil
	}
	parts := make([]*big.Int, 0, 5)
	for _, tc := range []struct {
		tokens int64
		price  Points
	}{
		{usage.InputTokens, prices.InputPerMillion},
		{usage.OutputTokens, prices.OutputPerMillion},
		{usage.CacheTokens, prices.CachePerMillion},
		{usage.ThinkingTokens, prices.ThinkingPerMillion},
	} {
		v, err := tokenMicro(tc.tokens, tc.price)
		if err != nil {
			return ChatCharge{}, err
		}
		parts = append(parts, v)
	}
	tool := new(big.Int).Mul(big.NewInt(usage.ToolCalls), big.NewInt(int64(prices.PerToolCall)))
	tool.Mul(tool, big.NewInt(MicroPointsPerPoint))
	if !tool.IsInt64() {
		return ChatCharge{}, ErrOverflow
	}
	parts = append(parts, tool)

	total := new(big.Int)
	for _, p := range parts {
		total.Add(total, p)
	}
	if !total.IsInt64() {
		return ChatCharge{}, ErrOverflow
	}
	// Half-up to whole points, minimum 1 when the exact total is positive.
	rounded := new(big.Int).Add(total, big.NewInt(MicroPointsPerPoint/2))
	rounded.Quo(rounded, big.NewInt(MicroPointsPerPoint))
	if total.Sign() > 0 && rounded.Sign() == 0 {
		rounded.SetInt64(1)
	}
	if !rounded.IsInt64() {
		return ChatCharge{}, ErrOverflow
	}
	return ChatCharge{
		InputMicro:    parts[0].Int64(),
		OutputMicro:   parts[1].Int64(),
		CacheMicro:    parts[2].Int64(),
		ThinkingMicro: parts[3].Int64(),
		ToolMicro:     parts[4].Int64(),
		TotalMicro:    total.Int64(),
		TotalPoints:   Points(rounded.Int64()),
	}, nil
}

// CapCharge caps a charge at cap points (streaming interruption: bill the
// confirmable usage, capped at the pre-authorised amount). A negative cap
// is rejected; a cap of zero means no cap was authorised and is rejected
// too, so callers cannot silently zero a charge — pass the freeze amount.
func CapCharge(charge Points, cap Points) (Points, error) {
	if charge < 0 {
		return 0, invalidf("charge must not be negative: %d", int64(charge))
	}
	if cap <= 0 {
		return 0, invalidf("cap must be positive: %d", int64(cap))
	}
	if charge > cap {
		return cap, nil
	}
	return charge, nil
}

// --- Supply coverage ------------------------------------------------------

// SupplyCoverage is the verdict of the tenant supply check.
type SupplyCoverage struct {
	Available Points
	Required  Points
	// Sufficient is true when Available >= Required.
	Sufficient bool
	// Shortfall is Required - Available when insufficient, else 0.
	Shortfall Points
	// RemainingAfter is Available - Required when sufficient, else 0.
	RemainingAfter Points
}

// CheckSupplyCoverage decides whether a tenant's supply balance covers a
// request. Tenants may not over-issue points: when Sufficient is false
// the caller must fail the request and deduct no user points. Negative
// balances or requirements are rejected as data errors rather than
// treated as merely insufficient.
func CheckSupplyCoverage(available, required Points) (SupplyCoverage, error) {
	if available < 0 {
		return SupplyCoverage{}, invalidf("supply available must not be negative: %d", int64(available))
	}
	if required < 0 {
		return SupplyCoverage{}, invalidf("supply required must not be negative: %d", int64(required))
	}
	c := SupplyCoverage{Available: available, Required: required}
	if available >= required {
		c.Sufficient = true
		c.RemainingAfter = available - required
	} else {
		c.Shortfall = required - available
	}
	return c, nil
}

// RequireSupplyCoverage is CheckSupplyCoverage for call sites that want an
// error: it returns ErrInsufficientSupply (wrapped with the shortfall)
// when the tenant's supply does not cover the request.
func RequireSupplyCoverage(available, required Points) error {
	c, err := CheckSupplyCoverage(available, required)
	if err != nil {
		return err
	}
	if !c.Sufficient {
		return fmt.Errorf("%w: available %d, required %d, shortfall %d",
			ErrInsufficientSupply, int64(available), int64(required), int64(c.Shortfall))
	}
	return nil
}
