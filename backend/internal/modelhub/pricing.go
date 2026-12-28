package modelhub

import (
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
)

// ErrModelNotPriced rejects calls to a model whose effective supply or
// retail price is not configured above zero. Unpriced models are hidden
// from user/API model lists and must never reach the upstream, so a
// freshly imported model (prices default to 0) cannot be used for free.
var ErrModelNotPriced = errors.New("model is not priced")

// Billing modes, set by the platform admin per model spec. Supply and
// retail always share the same mode. Chat models use usage or per_request;
// image models use per_image or usage — the two sets never cross. This
// module is independent of scheduling: it only turns a spec's price
// configuration plus upstream usage into points.
const (
	BillingUsage      = "usage"       // per-token: input/output/cache/thinking/tool unit prices
	BillingPerRequest = "per_request" // chat only: flat points per request
	BillingPerImage   = "per_image"   // image only: flat points per delivered image
)

// ValidBillingMode reports whether mode may be used for appCode.
func ValidBillingMode(appCode, mode string) bool {
	switch appCode {
	case "chat":
		return mode == BillingUsage || mode == BillingPerRequest
	case "image":
		return mode == BillingPerImage || mode == BillingUsage
	}
	return false
}

// MeterUnitFor derives the meter unit from the billing mode; it is never
// configured separately, so the two cannot cross.
func MeterUnitFor(mode string) string {
	if mode == BillingUsage {
		return "1k_tokens"
	}
	return "call"
}

// Usage is the token breakdown reported by the upstream.
type Usage struct {
	Input    float64
	Output   float64
	Cache    float64
	Thinking float64
	Tool     float64
}

func (u Usage) Total() float64 {
	return u.Input + u.Output + u.Cache + u.Thinking + u.Tool
}

// UsageFromMap extracts token counts from an upstream usage object, covering
// OpenAI-style and Claude-style field names.
func UsageFromMap(raw map[string]any) Usage {
	num := func(keys ...string) float64 {
		for _, key := range keys {
			if value, ok := raw[key].(float64); ok {
				return value
			}
		}
		return 0
	}
	return Usage{
		Input:    num("prompt_tokens", "input_tokens"),
		Output:   num("completion_tokens", "output_tokens"),
		Cache:    num("cache_read_input_tokens", "cached_tokens", "cache_read_tokens", "cache_write_tokens"),
		Thinking: num("reasoning_tokens", "thinking_tokens"),
		Tool:     num("tool_tokens"),
	}
}

// ChatPrice is one spec's chat pricing. In usage mode RetailPrices and
// SupplyPrices hold per-1k-token unit prices keyed by
// input/output/cache/thinking/tool; DefaultRetail/DefaultSupply are the
// fallback per-1k rates, and in per_request mode the flat per-request
// points.
type ChatPrice struct {
	BillingMode   string
	DefaultSupply string
	DefaultRetail string
	RetailPrices  map[string]float64
	SupplyPrices  map[string]float64
}

// ParseChatPrice builds ChatPrice from stored spec columns.
func ParseChatPrice(billingMode, defaultSupply, defaultRetail, priceJSON, supplyPriceJSON string) ChatPrice {
	parse := func(raw string) map[string]float64 {
		prices := map[string]float64{}
		if strings.TrimSpace(raw) != "" {
			_ = json.Unmarshal([]byte(raw), &prices)
		}
		return prices
	}
	if billingMode != BillingPerRequest && billingMode != BillingPerImage {
		billingMode = BillingUsage
	}
	return ChatPrice{
		BillingMode:   billingMode,
		DefaultSupply: defaultSupply,
		DefaultRetail: defaultRetail,
		RetailPrices:  parse(priceJSON),
		SupplyPrices:  parse(supplyPriceJSON),
	}
}

func pointsValue(raw string) float64 {
	value, _ := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	return value
}

// hasUnitPrices reports whether per-key unit prices were actually filled
// in. The pricing page always submits every key, zeros included, so an
// all-zero map means "not filled" and the default rate applies.
func hasUnitPrices(prices map[string]float64) bool {
	for _, value := range prices {
		if value > 0 {
			return true
		}
	}
	return false
}

// sidePriced is the minimum priced check for one side (supply or retail)
// under usage billing: filled unit prices must price both input and
// output above zero (otherwise one direction is free); with no unit
// prices the default per-1k rate must be above zero.
func sidePriced(defaultRate string, prices map[string]float64) bool {
	if hasUnitPrices(prices) {
		return prices["input"] > 0 && prices["output"] > 0
	}
	return pointsValue(defaultRate) > 0
}

// Priced reports whether both sides of the price are configured above
// zero, so the model may be shown to users and called. Flat modes
// (per_request/per_image) need both flat prices above zero; usage mode
// needs each side priced per sidePriced. Callers pass effective prices
// (price_rule overrides already resolved into the defaults).
func (p ChatPrice) Priced() bool {
	if p.BillingMode == BillingPerRequest || p.BillingMode == BillingPerImage {
		return pointsValue(p.DefaultSupply) > 0 && pointsValue(p.DefaultRetail) > 0
	}
	return sidePriced(p.DefaultSupply, p.SupplyPrices) &&
		sidePriced(p.DefaultRetail, p.RetailPrices)
}

func ceilPoints(value float64) float64 {
	if value <= 0 {
		return 0
	}
	if value < 1 {
		return 1
	}
	return math.Ceil(value)
}

func usagePoints(prices map[string]float64, usage Usage) float64 {
	return (usage.Input*prices["input"] + usage.Output*prices["output"] +
		usage.Cache*prices["cache"] + usage.Thinking*prices["thinking"] +
		usage.Tool*prices["tool"]) / 1000
}

// PriceChat returns (retail, supply) points for one chat call.
func PriceChat(price ChatPrice, usage Usage) (retail, supply float64) {
	if price.BillingMode == BillingPerRequest {
		return ceilPoints(pointsValue(price.DefaultRetail)),
			ceilPoints(pointsValue(price.DefaultSupply))
	}
	if hasUnitPrices(price.RetailPrices) {
		retail = usagePoints(price.RetailPrices, usage)
	} else {
		total := usage.Total()
		if total == 0 {
			total = 1
		}
		retail = pointsValue(price.DefaultRetail) * total / 1000
	}
	switch {
	case hasUnitPrices(price.SupplyPrices):
		supply = usagePoints(price.SupplyPrices, usage)
	case pointsValue(price.DefaultRetail) > 0:
		// No explicit supply unit prices: scale retail by the default ratio.
		supply = retail * pointsValue(price.DefaultSupply) / pointsValue(price.DefaultRetail)
	default:
		total := usage.Total()
		if total == 0 {
			total = 1
		}
		supply = pointsValue(price.DefaultSupply) * total / 1000
	}
	return ceilPoints(retail), ceilPoints(supply)
}

// EstimateChatPoints is the pre-call reserve amount. Per-request pricing
// is exact; usage pricing reserves conservatively (input chars counted as
// tokens, output at the max_tokens cap) so settlement rarely exceeds the
// freeze. Settlement is capped at the reserve.
func EstimateChatPoints(price ChatPrice, inputChars, maxTokens int) (retail, supply float64) {
	if price.BillingMode == BillingPerRequest {
		return ceilPoints(pointsValue(price.DefaultRetail)), ceilPoints(pointsValue(price.DefaultSupply))
	}
	if maxTokens <= 0 {
		maxTokens = 1024
	}
	usage := Usage{Input: float64(inputChars + 256), Output: float64(maxTokens),
		Cache: float64(inputChars), Thinking: float64(maxTokens)}
	// Thinking/cache only count when explicitly priced; otherwise the
	// default-rate fallback below would double-count them.
	if hasUnitPrices(price.RetailPrices) {
		retail = usagePoints(price.RetailPrices, usage)
	} else {
		retail = pointsValue(price.DefaultRetail) * (usage.Input + usage.Output) / 1000
	}
	switch {
	case hasUnitPrices(price.SupplyPrices):
		supply = usagePoints(price.SupplyPrices, usage)
	case pointsValue(price.DefaultRetail) > 0:
		supply = retail * pointsValue(price.DefaultSupply) / pointsValue(price.DefaultRetail)
	default:
		supply = pointsValue(price.DefaultSupply) * (usage.Input + usage.Output) / 1000
	}
	return ceilPoints(retail), ceilPoints(supply)
}

// PriceUsage returns (retail, supply) points for token usage under usage
// pricing (chat or image). It is PriceChat restricted to usage mode.
func PriceUsage(price ChatPrice, usage Usage) (retail, supply float64) {
	price.BillingMode = BillingUsage
	return PriceChat(price, usage)
}

// EstimateImageUsagePoints is the pre-call reserve for an image model in
// usage mode: prompt tokens plus a per-image output allowance, priced as
// input-equivalent tokens. Settlement caps the actual charge at the
// reserve, and a missing upstream usage report settles at the reserve
// scaled by delivered/requested images.
func EstimateImageUsagePoints(price ChatPrice, promptChars, count int) (retail, supply float64) {
	if count < 1 {
		count = 1
	}
	tokens := float64(promptChars/4 + 8192*count)
	usage := Usage{Input: tokens}
	if hasUnitPrices(price.RetailPrices) {
		retail = usagePoints(price.RetailPrices, usage)
	} else {
		retail = pointsValue(price.DefaultRetail) * tokens / 1000
	}
	if hasUnitPrices(price.SupplyPrices) {
		supply = usagePoints(price.SupplyPrices, usage)
	} else if pointsValue(price.DefaultRetail) > 0 {
		supply = retail * pointsValue(price.DefaultSupply) / pointsValue(price.DefaultRetail)
	} else {
		supply = pointsValue(price.DefaultSupply) * tokens / 1000
	}
	return ceilPoints(retail), ceilPoints(supply)
}
