package modelhub

import (
	"encoding/json"
	"strings"
)

// Model classification for the fetch-models import dialog: every upstream
// model is labelled chat or image so the admin does not have to fix each
// row by hand. Upstream metadata wins when present; otherwise the model
// name is matched against the model catalog enum (catalog.go, the single
// maintained list of mainstream vendors/series). Non chat/image types
// (video/audio/embedding/rerank/other) are reported unsupported because
// this system only imports chat and image models today.

// classifyModel returns (appCode, supported). appCode is "chat" or
// "image"; supported is false for other catalog types.
func classifyModel(id string, metadata []string) (string, bool) {
	for _, hint := range metadata {
		h := strings.ToLower(strings.TrimSpace(hint))
		switch {
		case h == "":
			continue
		case strings.Contains(h, "video"):
			return "video", false
		case strings.Contains(h, "audio") || strings.Contains(h, "embedding") ||
			strings.Contains(h, "rerank") || strings.Contains(h, "speech") ||
			strings.Contains(h, "transcription"):
			return "chat", false
		case strings.Contains(h, "image") || strings.Contains(h, "text-to-image") || h == "t2i":
			return "image", true
		case strings.Contains(h, "chat") || strings.Contains(h, "completion") || h == "text" || strings.Contains(h, "language"):
			return "chat", true
		}
	}
	if entry, ok := LookupModel(id); ok {
		if entry.Supported {
			return entry.AppType, true
		}
		// 视频等暂不支持类型回实际类型作弹窗初始值，用户可逐行改；
		// 改成对话/生图以用户选择为准，仍选视频则导入时明确拦截。
		return entry.AppType, false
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
