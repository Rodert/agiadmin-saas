package modelhub

import "testing"

// 目录枚举代表模型：各厂商对话/生图/视频等类型与优先级防误判。
func TestLookupModelCatalog(t *testing.T) {
	cases := []struct {
		id        string
		vendor    string
		appType   string
		supported bool
	}{
		{"gpt-6.3-astra", "OpenAI", "chat", true},
		{"gpt-image-2", "OpenAI", "image", true},
		{"dall-e-3", "OpenAI", "image", true},
		{"sora-2", "OpenAI", "video", false},
		{"whisper-1", "通用", "audio", false},
		{"text-embedding-3-large", "通用", "embedding", false},
		{"o3-mini", "OpenAI", "chat", true},
		{"claude-sonnet-5", "Anthropic", "chat", true},
		{"gemini-3-pro", "Google", "chat", true},
		{"gemini-2.5-flash-image", "Google", "image", true},
		{"imagen-4", "Google", "image", true},
		{"nano-banana-pro", "Google", "image", true},
		{"veo-3", "Google", "video", false},
		{"grok-4.5", "xAI", "chat", true},
		{"grok-imagine-image", "xAI", "image", true},
		{"grok-imagine-video", "xAI", "video", false},
		{"deepseek-chat", "DeepSeek", "chat", true},
		{"deepseek-r1", "DeepSeek", "chat", true},
		{"qwen3-max", "阿里千问", "chat", true},
		{"qwen-vl-max", "阿里千问", "chat", true},
		{"qwen-image-plus", "阿里千问", "image", true},
		{"wanx-v1", "阿里千问", "image", true},
		{"wan2.2-t2v", "阿里千问", "video", false},
		{"abab6.5-chat", "MiniMax", "chat", true},
		{"hailuo-02", "MiniMax", "video", false},
		{"image-01", "MiniMax", "image", true},
		{"doubao-seed-1.6", "字节豆包", "chat", true},
		{"doubao-seedream-4", "字节豆包", "image", true},
		{"seedance-1.0", "字节豆包", "video", false},
		{"jimeng-3.0", "字节豆包", "image", true},
		{"glm-4.6", "智谱", "chat", true},
		{"cogview-4", "智谱", "image", true},
		{"cogvideox-3", "智谱", "video", false},
		{"kimi-k3", "Moonshot", "chat", true},
		{"ernie-4.5", "百度", "chat", true},
		{"hunyuan-turbos", "腾讯", "chat", true},
		{"spark-max", "讯飞", "chat", true},
		{"step-2", "阶跃星辰", "chat", true},
		{"yi-large", "零一万物", "chat", true},
		{"baichuan4", "百川", "chat", true},
		{"sensechat-5", "商汤", "chat", true},
		{"kling-v2", "快手", "video", false},
		{"kolors", "快手", "image", true},
		{"flux-pro-1.1", "Black Forest Labs", "image", true},
		{"stable-diffusion-xl", "Stability AI", "image", true},
		{"midjourney-v7", "Midjourney", "image", true},
		{"ideogram-3", "Ideogram", "image", true},
		{"runway-gen4", "Runway", "video", false},
		{"pika-2.2", "Pika", "video", false},
		{"luma-ray2", "Luma", "video", false},
		{"llama-4-maverick", "Meta", "chat", true},
		{"mistral-large", "Mistral", "chat", true},
		{"command-r-plus", "Cohere", "chat", true},
		{"bge-reranker-v2", "通用", "rerank", false},
		{"cosyvoice-v2", "通用", "audio", false},
	}
	for _, c := range cases {
		entry, ok := LookupModel(c.id)
		if !ok {
			t.Errorf("LookupModel(%q) not found", c.id)
			continue
		}
		if entry.Vendor != c.vendor || entry.AppType != c.appType || entry.Supported != c.supported {
			t.Errorf("LookupModel(%q) = %s/%s/%v want %s/%s/%v",
				c.id, entry.Vendor, entry.AppType, entry.Supported, c.vendor, c.appType, c.supported)
		}
	}
	if _, ok := LookupModel("totally-unknown-xyz"); ok {
		t.Error("unknown model should not match catalog")
	}
	if len(ModelCatalog()) < 60 {
		t.Errorf("catalog too small: %d entries", len(ModelCatalog()))
	}
}

// 手动选视频明确拒绝导入，不静默改成对话；对话/生图以用户选择为准。
func TestSpecInputVideoRejected(t *testing.T) {
	video := SpecInput{PublicModel: "sora-2", AppCode: "video"}
	if err := video.normalize(); err != ErrVideoUnsupported {
		t.Errorf("video normalize err = %v want ErrVideoUnsupported", err)
	}
	for _, app := range []string{"chat", "image"} {
		in := SpecInput{PublicModel: "some-model", AppCode: app}
		if err := in.normalize(); err != nil || in.AppCode != app {
			t.Errorf("%s normalize = %v, app=%s", app, err, in.AppCode)
		}
	}
	unknown := SpecInput{PublicModel: "x", AppCode: "audio"}
	if err := unknown.normalize(); err != ErrInput {
		t.Errorf("audio normalize err = %v want ErrInput", err)
	}
}
