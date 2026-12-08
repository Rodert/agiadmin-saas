package modelgate

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// claudeProvider speaks the Anthropic Messages protocol
// (POST /v1/messages, x-api-key + anthropic-version headers).
type claudeProvider struct {
	base *base
}

func (p *claudeProvider) Vendor() Vendor { return VendorClaude }

const claudeDefaultMaxTokens = 4096

// ---- request construction ----

func (p *claudeProvider) chatBody(req ChatRequest, stream bool) (map[string]any, error) {
	var system []string
	if req.System != "" {
		system = append(system, req.System)
	}
	msgs := make([]any, 0, len(req.Messages))
	for _, m := range req.Messages {
		switch m.Role {
		case RoleSystem:
			if m.Content != "" {
				system = append(system, m.Content)
			}
		case RoleTool:
			msgs = append(msgs, map[string]any{
				"role": RoleUser,
				"content": []any{map[string]any{
					"type":        "tool_result",
					"tool_use_id": m.ToolCallID,
					"content":     m.Content,
				}},
			})
		default:
			msgs = append(msgs, map[string]any{
				"role":    m.Role,
				"content": claudeContent(m),
			})
		}
	}
	if len(msgs) == 0 {
		return nil, invalidError(p.Vendor(), "at least one non-system message is required")
	}
	maxTokens := claudeDefaultMaxTokens
	if req.MaxTokens != nil {
		maxTokens = *req.MaxTokens
	}
	body := map[string]any{
		"model":      req.Model,
		"max_tokens": maxTokens,
		"messages":   msgs,
		"stream":     stream,
	}
	if len(system) > 0 {
		body["system"] = strings.Join(system, "\n\n")
	}
	if req.Temperature != nil {
		body["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		body["top_p"] = *req.TopP
	}
	if len(req.Stop) > 0 {
		body["stop_sequences"] = req.Stop
	}
	if len(req.Tools) > 0 {
		tools := make([]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			schema := t.Parameters
			if len(schema) == 0 {
				schema = json.RawMessage(`{"type":"object","properties":{}}`)
			}
			tools = append(tools, map[string]any{
				"name":         t.Name,
				"description":  t.Description,
				"input_schema": schema,
			})
		}
		body["tools"] = tools
	}
	switch {
	case req.ToolChoiceName != "":
		body["tool_choice"] = map[string]any{"type": "tool", "name": req.ToolChoiceName}
	case req.ToolChoice == ToolChoiceRequired:
		body["tool_choice"] = map[string]any{"type": "any"}
	case req.ToolChoice == ToolChoiceNone:
		body["tool_choice"] = map[string]any{"type": "none"}
	case req.ToolChoice == ToolChoiceAuto:
		body["tool_choice"] = map[string]any{"type": "auto"}
	}
	if req.ThinkingBudgetTokens > 0 {
		body["thinking"] = map[string]any{
			"type":          "enabled",
			"budget_tokens": req.ThinkingBudgetTokens,
		}
	}
	if err := mergeExtra(body, req.Extra); err != nil {
		return nil, invalidError(p.Vendor(), "%v", err)
	}
	return body, nil
}

func claudeContent(m Message) any {
	if len(m.Parts) == 0 && len(m.ToolCalls) == 0 {
		return m.Content
	}
	blocks := make([]any, 0, len(m.Parts)+len(m.ToolCalls)+1)
	if m.Content != "" {
		blocks = append(blocks, map[string]any{"type": "text", "text": m.Content})
	}
	for _, part := range m.Parts {
		switch part.Type {
		case "image_url":
			blocks = append(blocks, map[string]any{
				"type":   "image",
				"source": map[string]any{"type": "url", "url": part.ImageURL},
			})
		case "image_base64":
			mt := part.MediaType
			if mt == "" {
				mt = "image/png"
			}
			blocks = append(blocks, map[string]any{
				"type": "image",
				"source": map[string]any{
					"type":       "base64",
					"media_type": mt,
					"data":       part.Data,
				},
			})
		default:
			blocks = append(blocks, map[string]any{"type": "text", "text": part.Text})
		}
	}
	for _, c := range m.ToolCalls {
		input := json.RawMessage(c.Arguments)
		if len(input) == 0 || !json.Valid(input) {
			input = json.RawMessage(`{}`)
		}
		blocks = append(blocks, map[string]any{
			"type":  "tool_use",
			"id":    c.ID,
			"name":  c.Name,
			"input": input,
		})
	}
	return blocks
}

// ---- response parsing ----

type claudeUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
}

// normalize: Claude input_tokens already excludes cache reads/writes,
// so the buckets are disjoint as reported. output_tokens includes
// thinking tokens and Anthropic does not split them out, so thinking
// stays inside OutputTokens (ThinkingTokens=0).
func (u *claudeUsage) normalize(raw json.RawMessage) Usage {
	out := Usage{
		Confirmed:        true,
		Raw:              raw,
		InputTokens:      u.InputTokens,
		OutputTokens:     u.OutputTokens,
		CacheReadTokens:  u.CacheReadInputTokens,
		CacheWriteTokens: u.CacheCreationInputTokens,
	}
	out.TotalTokens = out.InputTokens + out.OutputTokens + out.CacheReadTokens + out.CacheWriteTokens
	return out
}

type claudeBlock struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	Thinking string          `json:"thinking"`
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Input    json.RawMessage `json:"input"`
}

type claudeChatResponse struct {
	ID         string        `json:"id"`
	Model      string        `json:"model"`
	Content    []claudeBlock `json:"content"`
	StopReason string        `json:"stop_reason"`
	Usage      *claudeUsage  `json:"usage"`
}

func (p *claudeProvider) Chat(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	if err := validateChat(p.Vendor(), req); err != nil {
		return ChatResponse{}, err
	}
	body, err := p.chatBody(req, false)
	if err != nil {
		return ChatResponse{}, err
	}
	ctx, cancel := p.base.withTimeout(ctx)
	defer cancel()
	raw, err := p.base.doJSON(ctx, http.MethodPost, "/messages", body, req.IdempotencyKey, callSubmit)
	if err != nil {
		return ChatResponse{}, err
	}
	var resp claudeChatResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return ChatResponse{Raw: raw}, &Error{
			Kind: KindDecode, Acceptance: AcceptanceUnknown, Vendor: p.Vendor(),
			Message: "unparsable upstream response", Err: err,
		}
	}
	out := ChatResponse{
		ID:              resp.ID,
		Model:           resp.Model,
		FinishReason:    normalizeFinishReason(resp.StopReason),
		RawFinishReason: resp.StopReason,
		Raw:             raw,
	}
	for _, block := range resp.Content {
		switch block.Type {
		case "text":
			out.Content += block.Text
		case "thinking":
			out.Reasoning += block.Thinking
		case "tool_use":
			args := string(block.Input)
			if args == "" {
				args = "{}"
			}
			out.ToolCalls = append(out.ToolCalls, ToolCall{ID: block.ID, Name: block.Name, Arguments: args})
		}
	}
	if resp.Usage != nil {
		out.Usage = resp.Usage.normalize(extractRaw(raw, "usage"))
	}
	out.Usage.ToolCalls = len(out.ToolCalls)
	return out, nil
}

// ---- streaming ----

type claudeStreamEvent struct {
	Type    string `json:"type"`
	Message *struct {
		ID    string       `json:"id"`
		Model string       `json:"model"`
		Usage *claudeUsage `json:"usage"`
	} `json:"message"`
	Index        int          `json:"index"`
	ContentBlock *claudeBlock `json:"content_block"`
	Delta        *struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Thinking    string `json:"thinking"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`
	Usage *claudeUsage `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

func (p *claudeProvider) ChatStream(ctx context.Context, req ChatRequest, onEvent func(StreamEvent) error) (ChatResponse, error) {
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
	httpReq, err := p.base.newRequest(ctx, http.MethodPost, "/messages", payload, req.IdempotencyKey, true)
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
	usage := claudeUsage{}
	haveUsage := false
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
		if data == "" {
			return nil
		}
		var event claudeStreamEvent
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			streamErr = &Error{Kind: KindDecode, Acceptance: AcceptanceAccepted, Vendor: p.Vendor(), Message: "unparsable stream event", Err: err}
			return streamErr
		}
		switch event.Type {
		case "message_start":
			if event.Message != nil {
				out.ID = event.Message.ID
				out.Model = event.Message.Model
				if event.Message.Usage != nil {
					usage = *event.Message.Usage
					haveUsage = true
				}
			}
		case "content_block_start":
			if event.ContentBlock != nil && event.ContentBlock.Type == "tool_use" {
				toolByIndex[event.Index] = &ToolCall{ID: event.ContentBlock.ID, Name: event.ContentBlock.Name}
				if err := emit(StreamEvent{Type: StreamEventDelta, ToolCallDelta: &ToolCallDelta{
					Index: event.Index, ID: event.ContentBlock.ID, Name: event.ContentBlock.Name,
				}}); err != nil {
					streamErr = callbackError(p.Vendor(), err)
					return streamErr
				}
			}
		case "content_block_delta":
			if event.Delta == nil {
				return nil
			}
			switch event.Delta.Type {
			case "text_delta":
				out.Content += event.Delta.Text
				if err := emit(StreamEvent{Type: StreamEventDelta, ContentDelta: event.Delta.Text}); err != nil {
					streamErr = callbackError(p.Vendor(), err)
					return streamErr
				}
			case "thinking_delta":
				out.Reasoning += event.Delta.Thinking
				if err := emit(StreamEvent{Type: StreamEventDelta, ReasoningDelta: event.Delta.Thinking}); err != nil {
					streamErr = callbackError(p.Vendor(), err)
					return streamErr
				}
			case "input_json_delta":
				cur := toolByIndex[event.Index]
				if cur == nil {
					cur = &ToolCall{}
					toolByIndex[event.Index] = cur
				}
				cur.Arguments += event.Delta.PartialJSON
				if err := emit(StreamEvent{Type: StreamEventDelta, ToolCallDelta: &ToolCallDelta{
					Index: event.Index, ArgumentsDelta: event.Delta.PartialJSON,
				}}); err != nil {
					streamErr = callbackError(p.Vendor(), err)
					return streamErr
				}
			}
		case "message_delta":
			if event.Delta != nil && event.Delta.StopReason != "" {
				out.RawFinishReason = event.Delta.StopReason
				out.FinishReason = normalizeFinishReason(event.Delta.StopReason)
			}
			if event.Usage != nil {
				// message_delta usage is cumulative output; input/cache
				// came with message_start.
				usage.OutputTokens = event.Usage.OutputTokens
				if event.Usage.InputTokens > 0 {
					usage.InputTokens = event.Usage.InputTokens
				}
				haveUsage = true
			}
		case "error":
			msg := ""
			if event.Error != nil {
				msg = event.Error.Message
			}
			streamErr = &Error{Kind: KindStream, Acceptance: AcceptanceAccepted, Vendor: p.Vendor(), Message: truncate(msg, 512)}
			return streamErr
		}
		return nil
	})
	out.ToolCalls = sortedToolCalls(toolByIndex)
	if haveUsage {
		out.Usage = usage.normalize(nil)
	}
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

// ---- image: not part of the Anthropic protocol ----

func (p *claudeProvider) SubmitImage(ctx context.Context, req ImageRequest) (ImageResult, error) {
	return ImageResult{}, unsupportedError(p.Vendor(), "image generation")
}

func (p *claudeProvider) QueryImage(ctx context.Context, taskID string) (ImageResult, error) {
	return ImageResult{}, unsupportedError(p.Vendor(), "image generation")
}
