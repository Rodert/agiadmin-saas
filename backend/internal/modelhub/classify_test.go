package modelhub

import "testing"

func TestClassifyModelByName(t *testing.T) {
	cases := []struct {
		id        string
		appCode   string
		supported bool
	}{
		{"gpt-6.3-astra", "chat", true},
		{"gpt-image-2", "image", true},
		{"gpt-image-2.5", "image", true},
		{"gpt-image-2.5-flare", "image", true},
		{"gpt-image-2.5-sunburst", "image", true},
		{"GPT-Image-2.6", "image", true},
		{"dall-e-3", "image", true},
		{"flux-pro-1.1", "image", true},
		{"imagen-4", "image", true},
		{"stable-diffusion-xl", "image", true},
		{"seedream-4", "image", true},
		{"jimeng-3", "image", true},
		{"wanx-v1", "image", true},
		{"cogview-4", "image", true},
		{"claude-sonnet-5", "chat", true},
		{"deepseek-chat", "chat", true},
		{"sora-2", "video", false},
		{"veo-3", "video", false},
		{"kling-v2", "video", false},
	}
	for _, c := range cases {
		appCode, supported := classifyModel(c.id, nil)
		if appCode != c.appCode || supported != c.supported {
			t.Errorf("classifyModel(%q) = %s,%v want %s,%v", c.id, appCode, supported, c.appCode, c.supported)
		}
	}
}

func TestClassifyModelMetadataWins(t *testing.T) {
	if appCode, _ := classifyModel("some-model", []string{"image"}); appCode != "image" {
		t.Errorf("metadata image = %s", appCode)
	}
	if appCode, _ := classifyModel("flux-chat", []string{"chat"}); appCode != "chat" {
		t.Errorf("metadata chat should win over name, got %s", appCode)
	}
	if _, supported := classifyModel("some-model", []string{"video"}); supported {
		t.Error("metadata video should be unsupported")
	}
}

func TestParseUpstreamModelsClassification(t *testing.T) {
	models, err := parseUpstreamModels([]byte(`{"data":[
		{"id":"gpt-6.3-astra"},
		{"id":"gpt-image-2"},
		{"id":"custom-x","type":"image"},
		{"id":"multi-y","capabilities":["text","image"]},
		{"id":"gen-z","capabilities":{"image_generation":true}},
		{"id":"sora-2"},
		"bare-image-model"
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct {
		appCode   string
		supported bool
	}{
		"gpt-6.3-astra":    {"chat", true},
		"gpt-image-2":      {"image", true},
		"custom-x":         {"image", true},
		"multi-y":          {"chat", true},
		"gen-z":            {"image", true},
		"sora-2":           {"video", false},
		"bare-image-model": {"image", true},
	}
	if len(models) != len(want) {
		t.Fatalf("models = %+v", models)
	}
	for _, m := range models {
		w := want[m.ID]
		if m.AppCode != w.appCode || m.Supported != w.supported {
			t.Errorf("%s = %s,%v want %s,%v", m.ID, m.AppCode, m.Supported, w.appCode, w.supported)
		}
	}
}
