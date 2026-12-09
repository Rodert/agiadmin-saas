package modelhub

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUpstreamRequestAuthHeaders(t *testing.T) {
	for _, providerType := range []string{"openai", "grok", "deepseek"} {
		req, err := upstreamRequest(context.Background(), providerType, "https://api.example.com", "sk-test-key")
		if err != nil {
			t.Fatal(err)
		}
		if req.URL.String() != "https://api.example.com/v1/models" {
			t.Errorf("%s url = %s", providerType, req.URL)
		}
		if req.Header.Get("Authorization") != "Bearer sk-test-key" {
			t.Errorf("%s authorization = %q", providerType, req.Header.Get("Authorization"))
		}
		if req.Header.Get("User-Agent") != "agiadmin-saas/1.0" {
			t.Errorf("%s user-agent = %q", providerType, req.Header.Get("User-Agent"))
		}
	}
	req, err := upstreamRequest(context.Background(), "claude", "https://api.anthropic.com/v1/", "sk-ant-key")
	if err != nil {
		t.Fatal(err)
	}
	if req.URL.String() != "https://api.anthropic.com/v1/models" {
		t.Errorf("claude url = %s", req.URL)
	}
	if req.Header.Get("x-api-key") != "sk-ant-key" || req.Header.Get("anthropic-version") != "2023-06-01" {
		t.Errorf("claude headers = %v", req.Header)
	}
	if req.Header.Get("Authorization") != "" {
		t.Errorf("claude must not send Bearer: %q", req.Header.Get("Authorization"))
	}
}

func TestParseUpstreamModels(t *testing.T) {
	models, err := parseUpstreamModels([]byte(`{"data":[{"id":"gpt-x","owned_by":"openai"},{"id":"gpt-x"},{"id":""}]}`))
	if err != nil || len(models) != 1 || models[0].ID != "gpt-x" || models[0].OwnedBy != "openai" {
		t.Fatalf("models = %+v, %v", models, err)
	}
	models, err = parseUpstreamModels([]byte(`{"models":[{"id":"claude-x","display_name":"Claude X"}]}`))
	if err != nil || len(models) != 1 || models[0].DisplayName != "Claude X" {
		t.Fatalf("models = %+v, %v", models, err)
	}
	if _, err := parseUpstreamModels([]byte(`not json`)); err == nil {
		t.Fatal("expected parse error")
	}
}

func TestFetchModelsAgainstUpstream(t *testing.T) {
	var gotAuth, gotUA string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotUA = r.Header.Get("Authorization"), r.UserAgent()
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"model-a"},{"id":"model-b"}]}`))
	}))
	defer upstream.Close()

	// FetchModels needs a channel row; exercise the request path through a
	// nil-DB-free seam by checking the built request against the test server.
	req, err := upstreamRequest(context.Background(), "openai", upstream.URL, "sk-live")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || gotAuth != "Bearer sk-live" || gotUA != "agiadmin-saas/1.0" {
		t.Fatalf("status=%d auth=%q ua=%q", resp.StatusCode, gotAuth, gotUA)
	}
}

func TestMaskAndResolveSecret(t *testing.T) {
	t.Setenv("CHANNEL_TEST_KEY", "sk-from-env-1234")
	if got := ResolveSecret("CHANNEL_TEST_KEY"); got != "sk-from-env-1234" {
		t.Errorf("ResolveSecret env = %q", got)
	}
	if got := ResolveSecret("sk-raw-key-5678"); got != "sk-raw-key-5678" {
		t.Errorf("ResolveSecret raw = %q", got)
	}
	masked := MaskSecret("sk-raw-key-5678")
	if masked != "sk-r****5678" || strings.Contains(masked, "raw-key") {
		t.Errorf("MaskSecret = %q", masked)
	}
	if MaskSecret("") != "" || MaskSecret("short") != "****" {
		t.Error("MaskSecret empty/short mismatch")
	}
}

func TestSpecInputNormalizeMappingDefaults(t *testing.T) {
	in := SpecInput{Model: "public-x", DefaultSupply: "2", DefaultRetail: Decimal("3")}
	if err := in.normalize(); err != nil {
		t.Fatal(err)
	}
	if in.PublicModel != "public-x" || in.UpstreamModel != "public-x" || in.AppCode != "chat" || in.MeterUnit != "1k_tokens" {
		t.Fatalf("normalized = %+v", in)
	}
	mapped := SpecInput{Model: "public-y", UpstreamModel: "upstream-y", AppCode: "image"}
	if err := mapped.normalize(); err != nil {
		t.Fatal(err)
	}
	if mapped.UpstreamModel != "upstream-y" || mapped.MeterUnit != "call" || mapped.MaxQuantity != 4 {
		t.Fatalf("mapped = %+v", mapped)
	}
	bad := SpecInput{Model: "x", DefaultRetail: Decimal("-1")}
	if err := bad.normalize(); err == nil {
		t.Fatal("expected invalid price error")
	}
}
