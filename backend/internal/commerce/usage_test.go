package commerce_test

import (
	"errors"
	"math"
	"testing"

	"agiadmin/backend/internal/commerce"
)

func TestImageQuoteAndPartialSettlement(t *testing.T) {
	quote, err := commerce.QuoteImage(4, 50, 30) // retail 50/img, supply 30/img
	if err != nil {
		t.Fatal(err)
	}
	if quote.RetailFreeze != 200 || quote.SupplyRequired != 120 {
		t.Fatalf("QuoteImage = %+v; want freeze 200 supply 120", quote)
	}
	// Only 3 of 4 delivered: charge 3, release 1 on both sides.
	got, err := commerce.SettleImage(quote, 3)
	if err != nil {
		t.Fatal(err)
	}
	want := commerce.ImageSettlement{
		Requested: 4, Delivered: 3,
		RetailCharged: 150, RetailReleased: 50,
		SupplyConsumed: 90, SupplyReleased: 30,
	}
	if got != want {
		t.Fatalf("SettleImage = %+v; want %+v", got, want)
	}
}

func TestImageSettlementFullAndZeroDelivery(t *testing.T) {
	quote, _ := commerce.QuoteImage(2, 50, 30)
	full, err := commerce.SettleImage(quote, 2)
	if err != nil || full.RetailCharged != 100 || full.RetailReleased != 0 ||
		full.SupplyConsumed != 60 || full.SupplyReleased != 0 {
		t.Fatalf("full delivery = %+v, %v", full, err)
	}
	zero, err := commerce.SettleImage(quote, 0)
	if err != nil || zero.RetailCharged != 0 || zero.RetailReleased != 100 ||
		zero.SupplyConsumed != 0 || zero.SupplyReleased != 60 {
		t.Fatalf("zero delivery = %+v, %v", zero, err)
	}
	// Free tier prices are allowed.
	free, err := commerce.QuoteImage(1, 0, 0)
	if err != nil || free.RetailFreeze != 0 {
		t.Fatalf("free quote = %+v, %v", free, err)
	}
}

func TestImageRejects(t *testing.T) {
	for _, tc := range []struct {
		count          int
		retail, supply commerce.Points
	}{{0, 50, 30}, {-1, 50, 30}, {1, -1, 30}, {1, 50, -1}} {
		if _, err := commerce.QuoteImage(tc.count, tc.retail, tc.supply); !errors.Is(err, commerce.ErrInvalidInput) {
			t.Fatalf("QuoteImage(%+v) error = %v; want ErrInvalidInput", tc, err)
		}
	}
	if _, err := commerce.QuoteImage(2, commerce.Points(math.MaxInt64), 0); !errors.Is(err, commerce.ErrOverflow) {
		t.Fatalf("QuoteImage overflow error = %v; want ErrOverflow", err)
	}
	quote, _ := commerce.QuoteImage(2, 50, 30)
	for _, delivered := range []int{-1, 3} {
		if _, err := commerce.SettleImage(quote, delivered); !errors.Is(err, commerce.ErrInvalidInput) {
			t.Fatalf("SettleImage delivered %d error = %v; want ErrInvalidInput", delivered, err)
		}
	}
	tampered := quote
	tampered.RetailFreeze++
	if _, err := commerce.SettleImage(tampered, 1); !errors.Is(err, commerce.ErrInvalidInput) {
		t.Fatalf("SettleImage tampered quote error = %v; want ErrInvalidInput", err)
	}
}

func TestPriceChatAllCategories(t *testing.T) {
	usage := commerce.ChatUsage{
		InputTokens: 1_000_000, OutputTokens: 500_000, CacheTokens: 2_000_000,
		ThinkingTokens: 100_000, ToolCalls: 2,
	}
	prices := commerce.ChatPrices{
		InputPerMillion: 200, OutputPerMillion: 800, CachePerMillion: 20,
		ThinkingPerMillion: 800, PerToolCall: 5,
	}
	got, err := commerce.PriceChat(usage, prices)
	if err != nil {
		t.Fatal(err)
	}
	// 200 + 400 + 40 + 80 + 10 = 730 points exactly.
	want := commerce.ChatCharge{
		InputMicro: 200_000_000, OutputMicro: 400_000_000, CacheMicro: 40_000_000,
		ThinkingMicro: 80_000_000, ToolMicro: 10_000_000,
		TotalMicro: 730_000_000, TotalPoints: 730,
	}
	if got != want {
		t.Fatalf("PriceChat = %+v; want %+v", got, want)
	}
	if usage.TotalTokens() != 3_600_000 {
		t.Fatalf("TotalTokens = %d; want 3600000", usage.TotalTokens())
	}
}

func TestPriceChatRoundingAndMinimum(t *testing.T) {
	prices := commerce.ChatPrices{InputPerMillion: 1}
	cases := []struct {
		tokens int64
		want   commerce.Points
	}{
		{0, 0},         // no usage, no charge
		{1, 1},         // exact 0.000001 pt: minimum 1, never free
		{499_999, 1},   // below half: minimum 1
		{500_000, 1},   // exactly half: half-up to 1
		{1_499_999, 1}, // 1.499999 -> 1
		{1_500_000, 2}, // 1.5 -> half-up 2
		{2_500_000, 3}, // 2.5 -> half-up 3 (not banker's)
	}
	for _, tc := range cases {
		got, err := commerce.PriceChat(commerce.ChatUsage{InputTokens: tc.tokens}, prices)
		if err != nil || got.TotalPoints != tc.want {
			t.Fatalf("PriceChat(%d tokens) = %d, %v; want %d, nil",
				tc.tokens, got.TotalPoints, err, tc.want)
		}
	}
	// All-zero prices charge zero even with usage.
	got, err := commerce.PriceChat(commerce.ChatUsage{InputTokens: 1_000_000, ToolCalls: 3},
		commerce.ChatPrices{})
	if err != nil || got.TotalPoints != 0 || got.TotalMicro != 0 {
		t.Fatalf("PriceChat free = %+v, %v", got, err)
	}
}

func TestPriceChatRejectsAndOverflow(t *testing.T) {
	if _, err := commerce.PriceChat(commerce.ChatUsage{OutputTokens: -1},
		commerce.ChatPrices{}); !errors.Is(err, commerce.ErrInvalidInput) {
		t.Fatalf("negative usage error = %v; want ErrInvalidInput", err)
	}
	if _, err := commerce.PriceChat(commerce.ChatUsage{},
		commerce.ChatPrices{CachePerMillion: -1}); !errors.Is(err, commerce.ErrInvalidInput) {
		t.Fatalf("negative price error = %v; want ErrInvalidInput", err)
	}
	if _, err := commerce.PriceChat(
		commerce.ChatUsage{InputTokens: math.MaxInt64},
		commerce.ChatPrices{InputPerMillion: 2}); !errors.Is(err, commerce.ErrOverflow) {
		t.Fatalf("overflow error = %v; want ErrOverflow", err)
	}
}

func TestCapCharge(t *testing.T) {
	if got, err := commerce.CapCharge(730, 500); err != nil || got != 500 {
		t.Fatalf("CapCharge(730,500) = %d, %v; want 500, nil", got, err)
	}
	if got, err := commerce.CapCharge(300, 500); err != nil || got != 300 {
		t.Fatalf("CapCharge(300,500) = %d, %v; want 300, nil", got, err)
	}
	for _, tc := range [][2]commerce.Points{{-1, 500}, {300, 0}, {300, -1}} {
		if _, err := commerce.CapCharge(tc[0], tc[1]); !errors.Is(err, commerce.ErrInvalidInput) {
			t.Fatalf("CapCharge(%v) error = %v; want ErrInvalidInput", tc, err)
		}
	}
}

func TestSupplyCoverage(t *testing.T) {
	got, err := commerce.CheckSupplyCoverage(120, 120) // exactly enough
	if err != nil || !got.Sufficient || got.RemainingAfter != 0 || got.Shortfall != 0 {
		t.Fatalf("exact coverage = %+v, %v", got, err)
	}
	got, err = commerce.CheckSupplyCoverage(200, 120)
	if err != nil || !got.Sufficient || got.RemainingAfter != 80 {
		t.Fatalf("ample coverage = %+v, %v", got, err)
	}
	got, err = commerce.CheckSupplyCoverage(119, 120)
	if err != nil || got.Sufficient || got.Shortfall != 1 || got.RemainingAfter != 0 {
		t.Fatalf("short coverage = %+v, %v", got, err)
	}
	// Zero requirement is always covered, even with zero supply.
	if got, err = commerce.CheckSupplyCoverage(0, 0); err != nil || !got.Sufficient {
		t.Fatalf("zero coverage = %+v, %v", got, err)
	}
	if err := commerce.RequireSupplyCoverage(120, 120); err != nil {
		t.Fatalf("RequireSupplyCoverage sufficient = %v; want nil", err)
	}
	if err := commerce.RequireSupplyCoverage(119, 120); !errors.Is(err, commerce.ErrInsufficientSupply) {
		t.Fatalf("RequireSupplyCoverage short = %v; want ErrInsufficientSupply", err)
	}
	for _, tc := range [][2]commerce.Points{{-1, 0}, {0, -1}} {
		if _, err := commerce.CheckSupplyCoverage(tc[0], tc[1]); !errors.Is(err, commerce.ErrInvalidInput) {
			t.Fatalf("CheckSupplyCoverage(%v) error = %v; want ErrInvalidInput", tc, err)
		}
	}
}
