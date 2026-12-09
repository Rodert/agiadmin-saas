package modelhub

import "testing"

func TestPriceChatPerRequest(t *testing.T) {
	price := ParseChatPrice(BillingPerRequest, "7", "10", `{"input":999}`, "")
	retail, supply := PriceChat(price, Usage{Input: 100000, Output: 100000})
	if retail != 10 || supply != 7 {
		t.Fatalf("per_request = retail %v supply %v; want 10/7 regardless of usage", retail, supply)
	}
	estRetail, estSupply := EstimateChatPoints(price, 4000, 1024)
	if estRetail != 10 || estSupply != 7 {
		t.Fatalf("estimate = %v/%v; want exact 10/7", estRetail, estSupply)
	}
}

func TestPriceChatUsageUnitPrices(t *testing.T) {
	price := ParseChatPrice(BillingUsage, "0", "0",
		`{"input":10,"output":20,"cache":2,"thinking":30,"tool":5}`,
		`{"input":5,"output":10,"cache":1,"thinking":15,"tool":2}`)
	usage := Usage{Input: 1000, Output: 500, Cache: 1000, Thinking: 100, Tool: 200}
	// retail: 10 + 10 + 2 + 3 + 1 = 26; supply: 5 + 5 + 1 + 1.5 + 0.4 = 12.9 -> 13
	retail, supply := PriceChat(price, usage)
	if retail != 26 || supply != 13 {
		t.Fatalf("usage = retail %v supply %v; want 26/13", retail, supply)
	}
}

func TestPriceChatUsageFallbackAndSupplyRatio(t *testing.T) {
	// No unit prices: default per-1k rates over total tokens.
	price := ParseChatPrice(BillingUsage, "2", "4", "", "")
	retail, supply := PriceChat(price, Usage{Input: 1500, Output: 500})
	if retail != 8 || supply != 4 {
		t.Fatalf("fallback = retail %v supply %v; want 8/4", retail, supply)
	}
	// Retail unit prices without supply unit prices: supply scales by ratio.
	price = ParseChatPrice(BillingUsage, "1", "4", `{"input":8}`, "")
	retail, supply = PriceChat(price, Usage{Input: 1000})
	if retail != 8 || supply != 2 {
		t.Fatalf("ratio = retail %v supply %v; want 8/2", retail, supply)
	}
	// Minimum charge is 1 point when priced above zero.
	price = ParseChatPrice(BillingUsage, "1", "1", "", "")
	retail, _ = PriceChat(price, Usage{Input: 1})
	if retail != 1 {
		t.Fatalf("minimum retail = %v; want 1", retail)
	}
}

func TestUsageFromMapVendorFields(t *testing.T) {
	openai := UsageFromMap(map[string]any{"prompt_tokens": float64(10), "completion_tokens": float64(5), "cached_tokens": float64(3), "reasoning_tokens": float64(2)})
	if openai.Input != 10 || openai.Output != 5 || openai.Cache != 3 || openai.Thinking != 2 {
		t.Fatalf("openai usage = %+v", openai)
	}
	claude := UsageFromMap(map[string]any{"input_tokens": float64(10), "output_tokens": float64(5), "cache_read_input_tokens": float64(3)})
	if claude.Input != 10 || claude.Output != 5 || claude.Cache != 3 {
		t.Fatalf("claude usage = %+v", claude)
	}
}

func TestBillingModesNeverCross(t *testing.T) {
	for _, tc := range []struct {
		app, mode string
		valid     bool
	}{
		{"chat", BillingUsage, true}, {"chat", BillingPerRequest, true}, {"chat", BillingPerImage, false},
		{"image", BillingPerImage, true}, {"image", BillingUsage, true}, {"image", BillingPerRequest, false},
	} {
		if got := ValidBillingMode(tc.app, tc.mode); got != tc.valid {
			t.Fatalf("ValidBillingMode(%s,%s)=%v want %v", tc.app, tc.mode, got, tc.valid)
		}
		in := SpecInput{PublicModel: "m", AppCode: tc.app, BillingMode: tc.mode, DefaultSupply: "1", DefaultRetail: "2"}
		if err := in.normalize(); (err == nil) != tc.valid {
			t.Fatalf("normalize(%s,%s) err=%v valid=%v", tc.app, tc.mode, err, tc.valid)
		}
		if tc.valid && in.MeterUnit != MeterUnitFor(tc.mode) {
			t.Fatalf("meter unit %s not derived from %s", in.MeterUnit, tc.mode)
		}
	}
	// Defaults: chat usage, image per_image; token prices cleared off usage.
	chat := SpecInput{PublicModel: "m", AppCode: "chat", DefaultSupply: "1", DefaultRetail: "2"}
	if err := chat.normalize(); err != nil || chat.BillingMode != BillingUsage {
		t.Fatalf("chat default = %s err=%v", chat.BillingMode, err)
	}
	image := SpecInput{PublicModel: "m", AppCode: "image", DefaultSupply: "1", DefaultRetail: "2",
		PriceJSON: []byte(`{"input":9}`)}
	if err := image.normalize(); err != nil || image.BillingMode != BillingPerImage || string(image.PriceJSON) != "{}" {
		t.Fatalf("image default = %s price=%s err=%v", image.BillingMode, image.PriceJSON, err)
	}
}
