package modelhub

import "strings"

// 模型枚举目录（重要枚举/配置的集中维护处，2026-12-28 用户定版）
//
// 主流厂商与模型系列在这里一条一条枚举：厂商、系列、模型名匹配模式、
// 应用类型、本系统当前是否支持、备注。获取模型导入时的类型识别
// （classify.go）查这份目录推断；平台后台「模型服务 → 模型目录」
// 只读展示本目录，暂不允许在后台修改。
//
// 增减模型：直接改本文件 modelCatalog 列表，同步更新
// docs/business-logic.md「模型枚举目录」一节与 vision.md，整批提交。
//
// 匹配规则：模式对小写化模型名做 prefix（前缀）或 contains（包含）
// 匹配；列表顺序即优先级，从上到下第一条命中生效。因此具体类型
// （生图/视频/音频/向量）必须排在同厂商对话通用规则之前，例如
// gpt-image 在 gpt- 之前、qwen-image 在 qwen 之前，避免多模态对话
// 模型被误判生图、生图模型被误判对话。
//
// 应用类型：chat 对话、image 生图、video 视频、audio 音频（语音/音乐）、
// embedding 向量、rerank 重排、other 其他。本系统当前只支持 chat 与
// image 导入使用，其余类型 supported=false，导入弹窗禁用勾选。

type CatalogEntry struct {
	Vendor    string   `json:"vendor"`
	Series    string   `json:"series"`
	Match     string   `json:"match"` // prefix | contains
	Patterns  []string `json:"patterns"`
	AppType   string   `json:"app_type"`
	Supported bool     `json:"supported"`
	Note      string   `json:"note"`
}

// e 构造一条枚举；supported 由应用类型派生（仅 chat/image 当前支持）。
func e(vendor, series, appType, match, note string, patterns ...string) CatalogEntry {
	return CatalogEntry{
		Vendor: vendor, Series: series, Match: match, Patterns: patterns,
		AppType: appType, Supported: appType == "chat" || appType == "image",
		Note: note,
	}
}

var modelCatalog = []CatalogEntry{
	// ---------- 通用非对话类型（关键词明确，优先于厂商对话规则）----------
	e("通用", "重排 Rerank", "rerank", "contains", "检索重排，本系统暂不支持", "rerank", "reranker"),
	e("通用", "向量 Embedding", "embedding", "contains", "文本向量化，本系统暂不支持", "embedding", "bge-", "jina-embeddings", "voyage-", "text2vec", "gte-"),
	e("通用", "语音合成 TTS", "audio", "contains", "本系统暂不支持", "tts", "cosyvoice", "fish-speech", "xtts", "elevenlabs", "speech-"),
	e("通用", "语音识别 ASR", "audio", "contains", "本系统暂不支持", "whisper", "paraformer", "sensevoice", "funasr", "transcribe", "-asr", "asr-"),
	e("通用", "音乐生成", "audio", "contains", "本系统暂不支持", "suno", "udio", "musicgen", "stable-audio", "lyria", "music-"),
	e("通用", "审核 Moderation", "other", "contains", "内容审核模型，本系统暂不支持", "moderation"),

	// ---------- OpenAI ----------
	e("OpenAI", "GPT Image 生图", "image", "contains", "gpt-image 系列", "gpt-image", "chatgpt-image"),
	e("OpenAI", "DALL·E 生图", "image", "contains", "", "dall-e", "dalle"),
	e("OpenAI", "Sora 视频", "video", "contains", "本系统暂不支持视频", "sora"),
	e("OpenAI", "GPT 对话", "chat", "prefix", "含多模态对话，不误判生图", "gpt-", "chatgpt"),
	e("OpenAI", "o 系列推理", "chat", "prefix", "o1/o3/o4 推理模型", "o1-", "o1", "o3-", "o3", "o4-"),
	e("OpenAI", "Codex 编程", "chat", "contains", "", "codex"),

	// ---------- Anthropic ----------
	e("Anthropic", "Claude 对话", "chat", "contains", "含多模态对话", "claude"),

	// ---------- Google ----------
	e("Google", "Imagen 生图", "image", "contains", "", "imagen"),
	e("Google", "Nano Banana 生图", "image", "contains", "Gemini 生图昵称", "nano-banana"),
	e("Google", "Gemini 生图", "image", "contains", "gemini-*-image 生图型号", "gemini-image", "flash-image"),
	e("Google", "Veo 视频", "video", "contains", "本系统暂不支持视频", "veo"),
	e("Google", "Gemini 对话", "chat", "contains", "含多模态对话，不误判生图", "gemini"),
	e("Google", "Gemma 开源对话", "chat", "contains", "", "gemma"),

	// ---------- xAI ----------
	e("xAI", "Grok Imagine 视频", "video", "contains", "本系统暂不支持视频", "grok-imagine-video", "imagine-video"),
	e("xAI", "Grok Imagine 生图", "image", "contains", "", "grok-imagine", "imagine-image"),
	e("xAI", "Grok 对话", "chat", "contains", "", "grok"),

	// ---------- DeepSeek ----------
	e("DeepSeek", "Janus 生图", "image", "contains", "多模态理解/生成", "janus"),
	e("DeepSeek", "DeepSeek 对话", "chat", "contains", "含 R1 推理、V 系列", "deepseek"),

	// ---------- 阿里千问 ----------
	e("阿里千问", "Qwen Image 生图", "image", "contains", "", "qwen-image"),
	e("阿里千问", "通义万相生图", "image", "contains", "wanx 系列", "wanx", "通义万相"),
	e("阿里千问", "万相视频", "video", "contains", "Wan 视频系列，本系统暂不支持", "wan2", "wan-", "wan-video"),
	e("阿里千问", "Qwen 对话", "chat", "contains", "含 qwen-vl/qwen-audio 多模态、qwq/qvq 推理", "qwen", "qwq", "qvq"),

	// ---------- MiniMax ----------
	e("MiniMax", "海螺 Hailuo 视频", "video", "contains", "本系统暂不支持视频", "hailuo", "海螺"),
	e("MiniMax", "MiniMax 生图", "image", "contains", "image-01 系列", "minimax-image", "image-01"),
	e("MiniMax", "MiniMax 对话", "chat", "contains", "abab / MiniMax-M 系列", "abab", "minimax"),

	// ---------- 字节豆包 ----------
	e("字节豆包", "Seedream 生图", "image", "contains", "豆包生图", "seedream"),
	e("字节豆包", "Seedance 视频", "video", "contains", "本系统暂不支持视频", "seedance"),
	e("字节豆包", "即梦生图", "image", "contains", "即梦 Jimeng", "jimeng", "即梦"),
	e("字节豆包", "豆包对话", "chat", "contains", "doubao / seed 系列", "doubao", "豆包"),

	// ---------- 智谱 ----------
	e("智谱", "CogView 生图", "image", "contains", "", "cogview"),
	e("智谱", "CogVideo 视频", "video", "contains", "本系统暂不支持视频", "cogvideo"),
	e("智谱", "GLM 对话", "chat", "contains", "含 ChatGLM、GLM-4V 多模态", "glm", "chatglm"),

	// ---------- Moonshot Kimi ----------
	e("Moonshot", "Kimi 对话", "chat", "contains", "", "kimi", "moonshot"),

	// ---------- 百度文心 ----------
	e("百度", "文心一格生图", "image", "contains", "", "ernie-vilg", "文心一格"),
	e("百度", "文心 ERNIE 对话", "chat", "contains", "", "ernie", "文心"),

	// ---------- 腾讯混元 ----------
	e("腾讯", "混元生图", "image", "contains", "", "hunyuan-image", "混元生图"),
	e("腾讯", "混元视频", "video", "contains", "本系统暂不支持视频", "hunyuan-video"),
	e("腾讯", "混元对话", "chat", "contains", "", "hunyuan", "混元"),

	// ---------- 讯飞星火 ----------
	e("讯飞", "星火 Spark 对话", "chat", "contains", "", "spark", "星火"),

	// ---------- 阶跃星辰 ----------
	e("阶跃星辰", "Step 生图", "image", "contains", "step1x 编辑/生图", "step-1x", "step1x"),
	e("阶跃星辰", "Step 视频", "video", "contains", "本系统暂不支持视频", "stepvideo", "step-video"),
	e("阶跃星辰", "Step 对话", "chat", "prefix", "", "step-"),

	// ---------- 零一万物 ----------
	e("零一万物", "Yi 对话", "chat", "prefix", "yi-large/yi-vision 等", "yi-"),

	// ---------- 百川 ----------
	e("百川", "Baichuan 对话", "chat", "contains", "", "baichuan"),

	// ---------- 商汤 ----------
	e("商汤", "秒画生图", "image", "contains", "SenseMirage", "sensemirage", "秒画"),
	e("商汤", "日日新对话", "chat", "contains", "SenseChat / SenseNova", "sensechat", "sensenova"),

	// ---------- 快手可灵 ----------
	e("快手", "可灵 Kling 视频", "video", "contains", "本系统暂不支持视频", "kling", "可灵"),
	e("快手", "可图 Kolors 生图", "image", "contains", "", "kolors", "可图"),

	// ---------- 其他国内厂商 ----------
	e("书生", "InternLM 对话", "chat", "contains", "上海 AI Lab", "internlm", "internvl"),
	e("昆仑万维", "天工 Skywork 对话", "chat", "contains", "", "skywork", "天工"),
	e("生数科技", "Vidu 视频", "video", "contains", "本系统暂不支持视频", "vidu"),
	e("爱诗科技", "PixVerse 视频", "video", "contains", "本系统暂不支持视频", "pixverse"),
	e("硅基流动", "开源模型聚合", "chat", "contains", "上游聚合命名兜底见各厂商条目", "siliconflow"),

	// ---------- 海外生图 ----------
	e("Black Forest Labs", "FLUX 生图", "image", "contains", "", "flux"),
	e("Stability AI", "Stable Diffusion 生图", "image", "contains", "SDXL/SD3 系列", "stable-diffusion", "sdxl", "sd3", "stable-image"),
	e("Midjourney", "Midjourney 生图", "image", "contains", "", "midjourney", "mj-"),
	e("Ideogram", "Ideogram 生图", "image", "contains", "", "ideogram"),
	e("Recraft", "Recraft 生图", "image", "contains", "", "recraft"),
	e("Leonardo", "Leonardo 生图", "image", "contains", "Phoenix 系列", "leonardo", "phoenix"),
	e("Adobe", "Firefly 视频", "video", "contains", "本系统暂不支持视频", "firefly-video"),
	e("Adobe", "Firefly 生图", "image", "contains", "", "firefly"),
	e("Amazon", "Nova Canvas 生图", "image", "contains", "", "nova-canvas"),

	e("通用", "视频关键词", "video", "contains", "名称含 video/text-to-video 的视频模型兜底", "video", "text-to-video"),
	e("通用", "生图关键词", "image", "contains", "名称含 image/text-to-image 的生图模型兜底", "image", "text-to-image", "imagegen"),

	// ---------- 海外视频 ----------
	e("Runway", "Runway 视频", "video", "contains", "Gen-3/Gen-4，本系统暂不支持", "runway", "gen-3", "gen-4", "gen3", "gen4"),
	e("Pika", "Pika 视频", "video", "contains", "本系统暂不支持视频", "pika"),
	e("Luma", "Luma Ray 视频", "video", "contains", "本系统暂不支持视频", "luma", "ray-"),
	e("Amazon", "Nova Reel 视频", "video", "contains", "本系统暂不支持视频", "nova-reel"),

	// ---------- 海外对话 ----------
	e("Meta", "Llama 对话", "chat", "contains", "", "llama"),
	e("Mistral", "Mistral 对话", "chat", "contains", "含 Mixtral/Codestral/Pixtral/Ministral", "mistral", "mixtral", "codestral", "pixtral", "ministral", "devstral", "magistral"),
	e("Cohere", "Command 对话", "chat", "contains", "", "command", "cohere", "aya"),
	e("Microsoft", "Phi 对话", "chat", "prefix", "", "phi-"),
	e("NVIDIA", "Nemotron 对话", "chat", "contains", "", "nemotron"),
	e("Amazon", "Nova 对话", "chat", "contains", "", "nova-", "amazon.nova"),
	e("AI21", "Jamba 对话", "chat", "contains", "", "jamba"),
	e("Perplexity", "Sonar 对话", "chat", "contains", "联网问答", "sonar", "perplexity"),
	e("Falcon", "Falcon 对话", "chat", "contains", "TII", "falcon"),
	e("01.AI", "Yi 开源对话", "chat", "contains", "同零一万物 Yi", "01-ai"),
}

// ModelCatalog 返回枚举目录副本，供平台后台只读查看接口使用。
func ModelCatalog() []CatalogEntry {
	out := make([]CatalogEntry, len(modelCatalog))
	copy(out, modelCatalog)
	return out
}

// LookupModel 按目录顺序（优先级）匹配模型名，返回命中的枚举条目。
func LookupModel(id string) (CatalogEntry, bool) {
	name := strings.ToLower(strings.TrimSpace(id))
	for _, entry := range modelCatalog {
		for _, pattern := range entry.Patterns {
			p := strings.ToLower(pattern)
			if entry.Match == "prefix" {
				if strings.HasPrefix(name, p) {
					return entry, true
				}
			} else if strings.Contains(name, p) {
				return entry, true
			}
		}
	}
	return CatalogEntry{}, false
}
