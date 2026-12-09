package modelgate

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// openAIProvider serves OpenAI, Grok and DeepSeek: all three speak the
// OpenAI chat-completions protocol. Vendor quirks are isolated in the
// request builders / usage parsers below.
type openAIProvider struct {
	base *base
}

func (p *openAIProvider) Vendor() Vendor { return p.base.Vendor() }

// ---- request construction ----

func (p *openAIProvider) chatBody(req ChatRequest, stream bool) (map[string]any, error) {
	msgs := make([]any, 0, len(req.Messages)+1)
	if req.System != "" {
		msgs = append(msgs, map[string]any{"role": RoleSystem, "content": req.System})
	}
	for _, m := range req.Messages {
		msgs = append(msgs, openAIMessage(m))
	}
	body := map[string]any{
		"model":    req.Model,
		"messages": msgs,
		"stream":   stream,
	}
	if stream && !p.base.cfg.DisableStreamUsage {
		body["stream_options"] = map[string]any{"include_usage": true}
	}
	if req.MaxTokens != nil {
		// OpenAI's newer models renamed the field; relays and the other
		// vendors still take max_tokens. Caller can override via Extra
		// max_completion_tokens and leave MaxTokens unset.
		body["max_tokens"] = *req.MaxTokens
	}
	if req.Temperature != nil {
		body["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		body["top_p"] = *req.TopP
	}
	if len(req.Stop) > 0 {
		body["stop"] = req.Stop
	}
	if len(req.Tools) > 0 {
		tools := make([]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			params := t.Parameters
			if len(params) == 0 {
				params = json.RawMessage(`{"type":"object","properties":{}}`)
			}
			tools = append(tools, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        t.Name,
					"description": t.Description,
					"parameters":  params,
				},
			})
		}
		body["tools"] = tools
	}
	switch {
	case req.ToolChoiceName != "":
		body["tool_choice"] = map[string]any{
			"type":     "function",
			"function": map[string]any{"name": req.ToolChoiceName},
		}
	case req.ToolChoice != "":
		body["tool_choice"] = req.ToolChoice
	}
	if req.ReasoningEffort != "" {
		if p.base.cfg.Vendor == VendorDeepSeek {
			// DeepSeek toggles thinking mode instead of taking an effort.
			thinking := "enabled"
			if req.ReasoningEffort == "none" {
				thinking = "disabled"
			}
			body["thinking"] = map[string]any{"type": thinking}
		} else {
			body["reasoning_effort"] = req.ReasoningEffort
		}
	}
	if err := mergeExtra(body, req.Extra); err != nil {
		return nil, invalidError(p.Vendor(), "%v", err)
	}
	return body, nil
}

func openAIMessage(m Message) map[string]any {
	out := map[string]any{"role": m.Role}
	switch {
	case len(m.Parts) > 0:
		parts := make([]any, 0, len(m.Parts))
		for _, part := range m.Parts {
			switch part.Type {
			case "image_url":
				parts = append(parts, map[string]any{
					"type":      "image_url",
					"image_url": map[string]any{"url": part.ImageURL},
				})
			case "image_base64":
				mt := part.MediaType
				if mt == "" {
					mt = "image/png"
				}
				parts = append(parts, map[string]any{
					"type":      "image_url",
					"image_url": map[string]any{"url": "data:" + mt + ";base64," + part.Data},
				})
			default:
				parts = append(parts, map[string]any{"type": "text", "text": part.Text})
			}
		}
		out["content"] = parts
	case m.Content != "" || len(m.ToolCalls) == 0:
		out["content"] = m.Content
	default:
		out["content"] = nil
	}
	if len(m.ToolCalls) > 0 {
		calls := make([]any, 0, len(m.ToolCalls))
		for _, c := range m.ToolCalls {
			calls = append(calls, map[string]any{
				"id":   c.ID,
				"type": "function",
				"function": map[string]any{
					"name":      c.Name,
					"arguments": c.Arguments,
				},
			})
		}
		out["tool_calls"] = calls
	}
	if m.Role == RoleTool {
		out["tool_call_id"] = m.ToolCallID
		if m.Name != "" {
			out["name"] = m.Name
		}
	}
	return out
}

// ---- response parsing ----

type openAIUsage struct {
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	TotalTokens      int64 `json:"total_tokens"`
	// DeepSeek cache split.
	PromptCacheHitTokens  int64 `json:"prompt_cache_hit_tokens"`
	PromptCacheMissTokens int64 `json:"prompt_cache_miss_tokens"`
	PromptTokensDetails   *struct {
		CachedTokens int64 `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionTokensDetails *struct {
		ReasoningTokens int64 `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
	// Some relays report these directly.
	ReasoningTokens int64 `json:"reasoning_tokens"`
	ToolTokens      int64 `json:"tool_tokens"`
}

// normalize converts vendor usage into disjoint buckets. prompt_tokens
// includes cached tokens and completion_tokens includes reasoning
// tokens, so both are split out.
func (u *openAIUsage) normalize(raw json.RawMessage) Usage {
	out := Usage{Confirmed: true, Raw: raw, TotalTokens: u.TotalTokens, ToolTokens: u.ToolTokens}
	cacheRead := u.PromptCacheHitTokens
	if u.PromptTokensDetails != nil && u.PromptTokensDetails.CachedTokens > cacheRead {
		cacheRead = u.PromptTokensDetails.CachedTokens
	}
	out.CacheReadTokens = cacheRead
	out.InputTokens = u.PromptTokens - cacheRead
	if u.PromptCacheMissTokens > 0 {
		out.InputTokens = u.PromptCacheMissTokens
	}
	if out.InputTokens < 0 {
		out.InputTokens = 0
	}
	thinking := u.ReasoningTokens
	if u.CompletionTokensDetails != nil && u.CompletionTokensDetails.ReasoningTokens > thinking {
		thinking = u.CompletionTokensDetails.ReasoningTokens
	}
	out.ThinkingTokens = thinking
	out.OutputTokens = u.CompletionTokens - thinking
	if out.OutputTokens < 0 {
		out.OutputTokens = 0
	}
	if out.TotalTokens == 0 {
		out.TotalTokens = out.InputTokens + out.CacheReadTokens + out.OutputTokens + out.ThinkingTokens + out.ToolTokens
	}
	return out
}

type openAIToolCall struct {
	ID       string `json:"id"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type openAIChatResponse struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content          string           `json:"content"`
			ReasoningContent string           `json:"reasoning_content"`
			ToolCalls        []openAIToolCall `json:"tool_calls"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *openAIUsage `json:"usage"`
}

func normalizeFinishReason(raw string) string {
	switch raw {
	case "end_turn", "stop_sequence":
		return "stop"
	case "max_tokens":
		return "length"
	case "tool_use":
		return "tool_calls"
	case "refusal":
		return "content_filter"
	default:
		return raw
	}
}

func (p *openAIProvider) Chat(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	if err := validateChat(p.Vendor(), req); err != nil {
		return ChatResponse{}, err
	}
	body, err := p.chatBody(req, false)
	if err != nil {
		return ChatResponse{}, err
	}
	ctx, cancel := p.base.withTimeout(ctx)
	defer cancel()
	raw, err := p.base.doJSON(ctx, http.MethodPost, "/chat/completions", body, req.IdempotencyKey, callSubmit)
	if err != nil {
		return ChatResponse{}, err
	}
	var resp openAIChatResponse
	if err := json.Unmarshal(raw, &resp); err != nil || len(resp.Choices) == 0 {
		return ChatResponse{Raw: raw}, p.decodeError(raw, err)
	}
	choice := resp.Choices[0]
	out := ChatResponse{
		ID:              resp.ID,
		Model:           resp.Model,
		Content:         choice.Message.Content,
		Reasoning:       choice.Message.ReasoningContent,
		FinishReason:    normalizeFinishReason(choice.FinishReason),
		RawFinishReason: choice.FinishReason,
		Raw:             raw,
	}
	for _, c := range choice.Message.ToolCalls {
		out.ToolCalls = append(out.ToolCalls, ToolCall{ID: c.ID, Name: c.Function.Name, Arguments: c.Function.Arguments})
	}
	if resp.Usage != nil {
		out.Usage = resp.Usage.normalize(extractRaw(raw, "usage"))
	}
	out.Usage.ToolCalls = len(out.ToolCalls)
	return out, nil
}

// decodeError: a 2xx we cannot parse means the job almost certainly ran
// and may have billed: Unknown, never blindly resubmit.
func (p *openAIProvider) decodeError(raw json.RawMessage, err error) *Error {
	return &Error{
		Kind:       KindDecode,
		Acceptance: AcceptanceUnknown,
		Vendor:     p.Vendor(),
		Message:    "unparsable upstream response",
		Err:        err,
	}
}

func extractRaw(raw json.RawMessage, field string) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return m[field]
}

// ---- streaming ----

type openAIStreamChunk struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *openAIUsage `json:"usage"`
	Error *struct {
		Message string          `json:"message"`
		Code    json.RawMessage `json:"code"`
	} `json:"error"`
}

func (p *openAIProvider) ChatStream(ctx context.Context, req ChatRequest, onEvent func(StreamEvent) error) (ChatResponse, error) {
	if err := validateChat(p.Vendor(), req); err != nil {
		return ChatResponse{}, err
	}
	body, err := p.chatBody(req, true)
	if err != nil {
		return ChatResponse{}, err
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return ChatResponse{}, invalidError(p.Vendor(), "encode request: %v", err)
	}
	ctx, cancel := p.base.withTimeout(ctx)
	defer cancel()
	httpReq, err := p.base.newRequest(ctx, http.MethodPost, "/chat/completions", payload, req.IdempotencyKey, true)
	if err != nil {
		return ChatResponse{}, err
	}
	resp, err := p.base.client.Do(httpReq)
	if err != nil {
		return ChatResponse{}, p.base.transportError(ctx, err, callSubmit)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, p.base.maxBytes()))
		return ChatResponse{}, p.base.httpError(resp.StatusCode, data, resp.Header, callSubmit)
	}

	out := ChatResponse{}
	toolByIndex := map[int]*ToolCall{}
	emit := func(ev StreamEvent) error {
		if onEvent == nil {
			return nil
		}
		return onEvent(ev)
	}
	var streamErr error
	scanErr := scanSSE(resp.Body, func(ev sseEvent) error {
		data := strings.TrimSpace(ev.Data)
		if data == "" || data == "[DONE]" {
			return nil
		}
		var chunk openAIStreamChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			streamErr = &Error{Kind: KindDecode, Acceptance: AcceptanceAccepted, Vendor: p.Vendor(), Message: "unparsable stream chunk", Err: err}
			return streamErr
		}
		if chunk.Error != nil {
			streamErr = &Error{Kind: KindStream, Acceptance: AcceptanceAccepted, Vendor: p.Vendor(), Message: truncate(chunk.Error.Message, 512)}
			return streamErr
		}
		if chunk.ID != "" {
			out.ID = chunk.ID
		}
		if chunk.Model != "" {
			out.Model = chunk.Model
		}
		if chunk.Usage != nil {
			out.Usage = chunk.Usage.normalize(extractRaw(json.RawMessage(data), "usage"))
		}
		for _, choice := range chunk.Choices {
			delta := choice.Delta
			if delta.Content != "" || delta.ReasoningContent != "" {
				out.Content += delta.Content
				out.Reasoning += delta.ReasoningContent
				if err := emit(StreamEvent{Type: StreamEventDelta, ContentDelta: delta.Content, ReasoningDelta: delta.ReasoningContent}); err != nil {
					streamErr = callbackError(p.Vendor(), err)
					return streamErr
				}
			}
			for _, tc := range delta.ToolCalls {
				cur := toolByIndex[tc.Index]
				if cur == nil {
					cur = &ToolCall{}
					toolByIndex[tc.Index] = cur
				}
				if tc.ID != "" {
					cur.ID = tc.ID
				}
				if tc.Function.Name != "" {
					cur.Name += tc.Function.Name
				}
				cur.Arguments += tc.Function.Arguments
				if err := emit(StreamEvent{Type: StreamEventDelta, ToolCallDelta: &ToolCallDelta{
					Index: tc.Index, ID: tc.ID, Name: tc.Function.Name, ArgumentsDelta: tc.Function.Arguments,
				}}); err != nil {
					streamErr = callbackError(p.Vendor(), err)
					return streamErr
				}
			}
			if choice.FinishReason != nil && *choice.FinishReason != "" {
				out.RawFinishReason = *choice.FinishReason
				out.FinishReason = normalizeFinishReason(*choice.FinishReason)
			}
		}
		return nil
	})
	out.ToolCalls = sortedToolCalls(toolByIndex)
	out.Usage.ToolCalls = len(out.ToolCalls)
	if streamErr != nil {
		return out, streamErr
	}
	if scanErr != nil {
		return out, p.base.streamReadError(ctx, scanErr)
	}
	if err := emit(StreamEvent{Type: StreamEventDone, FinishReason: out.FinishReason, Usage: &out.Usage}); err != nil {
		return out, callbackError(p.Vendor(), err)
	}
	return out, nil
}

func sortedToolCalls(byIndex map[int]*ToolCall) []ToolCall {
	if len(byIndex) == 0 {
		return nil
	}
	idx := make([]int, 0, len(byIndex))
	for i := range byIndex {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	out := make([]ToolCall, 0, len(idx))
	for _, i := range idx {
		out = append(out, *byIndex[i])
	}
	return out
}

// callbackError: the caller aborted a stream that the upstream had
// already accepted; partial output in the returned response is what
// gets settled.
func callbackError(vendor Vendor, err error) *Error {
	return &Error{Kind: KindCanceled, Acceptance: AcceptanceAccepted, Vendor: vendor, Message: "stream aborted by caller", Err: err}
}

// streamReadError classifies a transport failure while reading a stream
// body: headers already arrived, so the job was accepted.
func (b *base) streamReadError(ctx context.Context, err error) *Error {
	e := b.transportError(ctx, err, callSubmit)
	e.Acceptance = AcceptanceAccepted
	e.Retryable = false
	if e.Kind == KindNetwork {
		e.Kind = KindStream
	}
	return e
}

// ---- image ----

type openAIImageResponse struct {
	ID     string `json:"id"`
	TaskID string `json:"task_id"`
	Status string `json:"status"`
	Data   []struct {
		URL           string `json:"url"`
		B64JSON       string `json:"b64_json"`
		RevisedPrompt string `json:"revised_prompt"`
	} `json:"data"`
	Usage *struct {
		InputTokens  int64 `json:"input_tokens"`
		OutputTokens int64 `json:"output_tokens"`
		TotalTokens  int64 `json:"total_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (p *openAIProvider) SubmitImage(ctx context.Context, req ImageRequest) (ImageResult, error) {
	if !p.Vendor().SupportsImage() {
		return ImageResult{}, unsupportedError(p.Vendor(), "image generation")
	}
	if err := validateImage(p.Vendor(), req); err != nil {
		return ImageResult{}, err
	}
	n := req.N
	if n == 0 {
		n = 1
	}
	body := map[string]any{"model": req.Model, "prompt": req.Prompt, "n": n}
	if req.Size != "" {
		body["size"] = req.Size
	}
	if req.Quality != "" {
		body["quality"] = req.Quality
	}
	if req.Style != "" {
		body["style"] = req.Style
	}
	if req.ResponseFormat != "" {
		body["response_format"] = req.ResponseFormat
	}
	if err := mergeExtra(body, req.Extra); err != nil {
		return ImageResult{}, invalidError(p.Vendor(), "%v", err)
	}
	ctx, cancel := p.base.withTimeout(ctx)
	defer cancel()
	raw, err := p.base.doJSON(ctx, http.MethodPost, "/images/generations", body, req.IdempotencyKey, callSubmit)
	if err != nil {
		return ImageResult{}, err
	}
	return p.parseImage(raw)
}

func (p *openAIProvider) QueryImage(ctx context.Context, taskID string) (ImageResult, error) {
	if !p.Vendor().SupportsImage() {
		return ImageResult{}, unsupportedError(p.Vendor(), "image generation")
	}
	if strings.TrimSpace(taskID) == "" {
		return ImageResult{}, invalidError(p.Vendor(), "task id is required")
	}
	tmpl := p.base.cfg.AsyncImageQueryPath
	if tmpl == "" {
		tmpl = "/v1/images/generations/{id}"
	}
	path := strings.ReplaceAll(tmpl, "{id}", url.PathEscape(taskID))
	ctx, cancel := p.base.withTimeout(ctx)
	defer cancel()
	raw, err := p.base.doJSON(ctx, http.MethodGet, path, nil, "", callQuery)
	if err != nil {
		return ImageResult{}, err
	}
	result, err := p.parseImage(raw)
	if err == nil && result.TaskID == "" {
		result.TaskID = taskID
	}
	return result, err
}

// parseImage accepts both synchronous completions (data present) and
// asynchronous relay acknowledgements (task id + pending status, no
// data yet). A failed status is a result, not a transport error: the
// job was accepted and finished unsuccessfully.
func (p *openAIProvider) parseImage(raw json.RawMessage) (ImageResult, error) {
	var resp openAIImageResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return ImageResult{Raw: raw}, p.decodeError(raw, err)
	}
	out := ImageResult{TaskID: resp.TaskID, Raw: raw}
	if out.TaskID == "" {
		out.TaskID = resp.ID
	}
	for _, d := range resp.Data {
		if d.URL == "" && d.B64JSON == "" {
			continue
		}
		out.Images = append(out.Images, Image{URL: d.URL, B64JSON: d.B64JSON, RevisedPrompt: d.RevisedPrompt})
	}
	switch strings.ToLower(resp.Status) {
	case "failed", "error", "cancelled", "canceled":
		out.Status = TaskFailed
		if resp.Error != nil {
			out.FailureReason = truncate(resp.Error.Message, 512)
		}
	case "pending", "queued", "submitted", "created":
		out.Status = TaskPending
	case "running", "processing", "in_progress":
		out.Status = TaskRunning
	default:
		if len(out.Images) > 0 {
			out.Status = TaskSucceeded
		} else if out.TaskID != "" {
			// Acknowledged with an id but no images and no explicit
			// status: treat as async pending, never resubmit.
			out.Status = TaskPending
		} else {
			return out, &Error{
				Kind:       KindDecode,
				Acceptance: AcceptanceUnknown,
				Vendor:     p.Vendor(),
				Message:    fmt.Sprintf("image response has neither data nor task id (status %q)", resp.Status),
			}
		}
	}
	out.Usage.Images = len(out.Images)
	if resp.Usage != nil {
		out.Usage.InputTokens = resp.Usage.InputTokens
		out.Usage.OutputTokens = resp.Usage.OutputTokens
		out.Usage.TotalTokens = resp.Usage.TotalTokens
		out.Usage.Confirmed = true
		out.Usage.Raw = extractRaw(raw, "usage")
	}
	return out, nil
}
