package modelhub

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseUpstreamPricingAndConversion(t *testing.T) {
	prices, err := parseUpstreamPricing([]byte(`{"success":true,"data":[
	 {"model_name":"gpt-x","quota_type":0,"model_ratio":1.25,"completion_ratio":4,"cache_ratio":0.1},
	 {"model_name":"img-x","quota_type":1,"model_price":0.04},
	 {"model_name":"unpriced","quota_type":0}
	]}`))
	if err != nil || len(prices) != 2 {
		t.Fatalf("prices = %+v, %v", prices, err)
	}
	specs := []syncSpec{
		{Spec: Spec{ID: 1, PublicModel: "gpt-x-public", UpstreamModel: "gpt-x", AppCode: "chat"},
			BillingMode: BillingUsage, DefaultSupply: "1", SupplyPriceJSON: `{"input":0.2,"output":0.8,"thinking":0.5}`},
		{Spec: Spec{ID: 2, PublicModel: "img-x", UpstreamModel: "img-x", AppCode: "image"},
			BillingMode: BillingPerImage, DefaultSupply: "3"},
		{Spec: Spec{ID: 3, PublicModel: "gpt-x-flat", UpstreamModel: "gpt-x", AppCode: "chat"},
			BillingMode: BillingPerRequest, DefaultSupply: "5"},
	}
	preview := buildPriceSyncRows(specs, prices)
	if len(preview.Items) != 3 || preview.UnmatchedUpstream != 0 {
		t.Fatalf("preview = %+v", preview)
	}
	byID := map[int64]PriceSyncRow{}
	for _, row := range preview.Items {
		byID[row.SpecID] = row
	}
	// ratio 1.25 -> 250 points/1M input, output x4, cache x0.1
	usage := byID[1]
	if !usage.Selectable || usage.UpstreamSupply["input"] != 250 ||
		usage.UpstreamSupply["output"] != 1000 || usage.UpstreamSupply["cache"] != 25 {
		t.Errorf("usage row = %+v", usage)
	}
	if usage.CurrentSupply["input"] != 200 || !usage.Changed {
		t.Errorf("usage current = %+v", usage.CurrentSupply)
	}
	if usage.newSupplyJSON != `{"cache":0.025,"input":0.25,"output":1,"thinking":0.5}` {
		t.Errorf("usage supply json = %s", usage.newSupplyJSON)
	}
	// $0.04 -> 4 points per image
	if flat := byID[2]; !flat.Selectable || flat.UpstreamSupply["flat"] != 4 || flat.newDefaultSupply != "4" {
		t.Errorf("flat row = %+v", flat)
	}
	// mode mismatch is reported, not applied
	if mismatch := byID[3]; mismatch.Selectable || mismatch.Reason == "" {
		t.Errorf("mismatch row = %+v", mismatch)
	}
}

func TestFetchUpstreamPricingUnavailable(t *testing.T) {
	official := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer official.Close()
	channel := channelSecret{ProviderType: "openai", Endpoint: official.URL + "/v1", SecretRef: "sk-test"}
	if _, err := fetchUpstreamPricing(context.Background(), channel); !errors.Is(err, ErrPricingUnavailable) {
		t.Fatalf("official err = %v", err)
	}
	if got := pricingURL("https://relay.example.com/v1/"); got != "https://relay.example.com/api/pricing" {
		t.Errorf("pricingURL = %s", got)
	}
	var gotPath, gotAuth string
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.Path, r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"success":true,"data":[{"model_name":"m","model_ratio":0.5,"completion_ratio":2}]}`))
	}))
	defer relay.Close()
	channel.Endpoint = relay.URL + "/v1"
	prices, err := fetchUpstreamPricing(context.Background(), channel)
	if err != nil || len(prices) != 1 || gotPath != "/api/pricing" || gotAuth != "Bearer sk-test" {
		t.Fatalf("prices=%+v err=%v path=%s auth=%q", prices, err, gotPath, gotAuth)
	}
}
