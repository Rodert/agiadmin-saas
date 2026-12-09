package modelhub

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

// Chat billing modes, set by the platform admin per model spec. Supply and
// retail always share the same mode. Image generation stays per-image and
// does not use this pricing. This module is independent of scheduling: it
// only turns a spec's price configuration plus upstream usage into points.
const (
	BillingUsage      = "usage"       // per-token: input/output/cache/thinking/tool unit prices
	BillingPerRequest = "per_request" // flat points per request
)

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
		Cache:    num("cache_read_input_tokens", "cached_tokens"),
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
	if billingMode != BillingPerRequest {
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
	if len(price.RetailPrices) > 0 {
		retail = usagePoints(price.RetailPrices, usage)
	} else {
		total := usage.Total()
		if total == 0 {
			total = 1
		}
		retail = pointsValue(price.DefaultRetail) * total / 1000
	}
	switch {
	case len(price.SupplyPrices) > 0:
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

// EstimateChatPoints is the pre-call balance check amount. Per-request
// pricing is exact; usage pricing estimates tokens from input size.
func EstimateChatPoints(price ChatPrice, inputChars, maxTokens int) (retail, supply float64) {
	if price.BillingMode == BillingPerRequest {
		return pointsValue(price.DefaultRetail), pointsValue(price.DefaultSupply)
	}
	tokens := float64(inputChars/4 + maxTokens + 256)
	usage := Usage{Input: tokens}
	if len(price.RetailPrices) > 0 {
		retail = usagePoints(price.RetailPrices, usage)
	} else {
		retail = pointsValue(price.DefaultRetail) * tokens / 1000
	}
	if len(price.SupplyPrices) > 0 {
		supply = usagePoints(price.SupplyPrices, usage)
	} else if pointsValue(price.DefaultRetail) > 0 {
		supply = retail * pointsValue(price.DefaultSupply) / pointsValue(price.DefaultRetail)
	} else {
		supply = pointsValue(price.DefaultSupply) * tokens / 1000
	}
	return retail, supply
}
