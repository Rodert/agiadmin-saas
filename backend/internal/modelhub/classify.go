package modelhub

import (
	"encoding/json"
	"strings"
)

// Model classification for the fetch-models import dialog: every upstream
// model is labelled chat or image so the admin does not have to fix each
// row by hand. Upstream metadata wins when present; otherwise the model
// name is matched against the keyword lists below. Video models are
// reported as unsupported because this system has no video app yet.

var imageNameKeywords = []string{
	"image", "dall-e", "dalle", "imagen", "flux", "stable-diffusion",
	"sdxl", "midjourney", "mj-", "ideogram", "recraft", "seedream",
	"jimeng", "即梦", "wanx", "通义万相", "cogview", "kolors",
	"playground-v", "gpt-image", "imagegen", "text-to-image", "t2i",
}

var videoNameKeywords = []string{
	"sora", "veo", "kling", "runway", "pika", "hailuo", "luma",
	"text-to-video", "t2v", "video",
}

// classifyModel returns (appCode, supported). appCode is "chat" or
// "image"; supported is false for video models.
func classifyModel(id string, metadata []string) (string, bool) {
	for _, hint := range metadata {
		h := strings.ToLower(strings.TrimSpace(hint))
		switch {
		case h == "":
			continue
		case strings.Contains(h, "video"):
			return "chat", false
		case strings.Contains(h, "image") || strings.Contains(h, "text-to-image") || h == "t2i":
			return "image", true
		case strings.Contains(h, "chat") || strings.Contains(h, "completion") || h == "text" || strings.Contains(h, "language"):
			return "chat", true
		}
	}
	name := strings.ToLower(id)
	for _, kw := range videoNameKeywords {
		if strings.Contains(name, kw) {
			return "chat", false
		}
	}
	for _, kw := range imageNameKeywords {
		if strings.Contains(name, kw) {
			return "image", true
		}
	}
	return "chat", true
}

// metadataHints flattens the classification-relevant upstream fields
// (type / capabilities / modalities / endpoints, New API style included)
// into plain strings. Explicit type fields come first so they win over
// loose capability lists (a multimodal chat model may list "image" as an
// input capability without being an image model).
func metadataHints(raw map[string]json.RawMessage) []string {
	var hints []string
	for _, key := range []string{
		"type", "model_type", "modelType", "category", "kind",
		"output_modalities", "outputModalities", "modalities",
		"supported_endpoints", "supportedEndpoints", "endpoint_type", "endpoints",
		"capabilities", "tags",
	} {
		value, ok := raw[key]
		if !ok {
			continue
		}
		for _, hint := range flattenJSONStrings(value) {
			// A bare "image" capability usually means image *input* on a
			// multimodal chat model; only explicit generation hints count.
			if (key == "capabilities" || key == "tags") && strings.EqualFold(strings.TrimSpace(hint), "image") {
				continue
			}
			hints = append(hints, hint)
		}
	}
	return hints
}

func flattenJSONStrings(value json.RawMessage) []string {
	var s string
	if json.Unmarshal(value, &s) == nil {
		return []string{s}
	}
	var list []json.RawMessage
	if json.Unmarshal(value, &list) == nil {
		var out []string
		for _, item := range list {
			out = append(out, flattenJSONStrings(item)...)
		}
		return out
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(value, &obj) == nil {
		var out []string
		for key, item := range obj {
			// {"image_generation": true} style capability maps.
			var enabled bool
			if json.Unmarshal(item, &enabled) == nil {
				if enabled {
					out = append(out, key)
				}
				continue
			}
			out = append(out, flattenJSONStrings(item)...)
		}
		return out
	}
	return nil
}
