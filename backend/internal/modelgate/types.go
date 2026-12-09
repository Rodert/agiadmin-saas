package modelgate

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// Vendor identifies an upstream protocol family. Grok and DeepSeek speak
// the OpenAI chat-completions protocol with vendor quirks; Claude speaks
// the Anthropic Messages protocol. Each vendor only ever calls its own
// models: the caller picks the vendor from the model's single route.
type Vendor string

const (
	VendorOpenAI   Vendor = "openai"
	VendorGrok     Vendor = "grok"
	VendorClaude   Vendor = "claude"
	VendorDeepSeek Vendor = "deepseek"
)

// Valid reports whether v is a supported vendor.
func (v Vendor) Valid() bool {
	switch v {
	case VendorOpenAI, VendorGrok, VendorClaude, VendorDeepSeek:
		return true
	}
	return false
}

// SupportsImage reports whether the vendor protocol has an image
// generation endpoint. Claude and DeepSeek do not; their adapters return
// an unsupported *Error instead of guessing a relay-specific endpoint.
func (v Vendor) SupportsImage() bool {
	return v == VendorOpenAI || v == VendorGrok
}

// DefaultBaseURL is the official API root used when Config.BaseURL is
// empty. Relay channels override it; nothing else changes.
func (v Vendor) DefaultBaseURL() string {
	switch v {
	case VendorOpenAI:
		return "https://api.openai.com/v1"
	case VendorGrok:
		return "https://api.x.ai/v1"
	case VendorClaude:
		return "https://api.anthropic.com/v1"
	case VendorDeepSeek:
		return "https://api.deepseek.com"
	}
	return ""
}

// Config configures one channel: one vendor, one base URL, one key.
// The caller resolves the channel (and its secret) from its own storage
// and hands the plaintext key in here; this package never persists it.
type Config struct {
	Vendor Vendor
	// BaseURL is the API root, with or without a trailing "/v1"
	// (e.g. "https://api.openai.com", "https://api.openai.com/v1" or a
	// relay root "https://relay.example/v1"). Empty means the vendor's
	// official root.
	BaseURL string
	// APIKey is sent as "Authorization: Bearer" (OpenAI family) or
	// "x-api-key" (Claude). Empty sends no auth header, for keyless
	// local relays.
	APIKey string
	// HTTPClient defaults to http.DefaultClient. Inject one to control
	// transport, proxies and connection pooling.
	HTTPClient *http.Client
	// Timeout, when > 0, bounds a whole call (including reading a
	// stream to completion) via context. Zero means only the caller's
	// context bounds the call. A timeout mid-submit classifies as
	// Unknown acceptance, never as safely retryable.
	Timeout time.Duration
	// Headers are extra headers sent on every request (relay routing
	// headers etc.). They cannot override auth or content type.
	Headers map[string]string
	// AnthropicVersion overrides the "anthropic-version" header
	// (default "2023-06-01"). Claude only.
	AnthropicVersion string
	// AsyncImageQueryPath is the relay task-query path template with a
	// "{id}" placeholder, e.g. "/v1/tasks/{id}". Default
	// "/v1/images/generations/{id}". Official OpenAI/Grok image APIs are
	// synchronous and have no query endpoint; QueryImage exists for
	// relays that accept image jobs asynchronously.
	AsyncImageQueryPath string
	// DisableStreamUsage stops asking OpenAI-family upstreams for the
	// final usage chunk (stream_options.include_usage), for relays that
	// reject unknown fields. Stream usage then reports Confirmed=false.
	DisableStreamUsage bool
	// MaxResponseBytes caps a single response body. Default 64 MiB
	// (base64 images are large).
	MaxResponseBytes int64
}

// Provider is the unified upstream interface consumed by httpapi (sync
// chat / streaming chat / sync image) and worker (async image submit +
// query, reconciliation). Implementations are safe for concurrent use.
//
// No method retries internally: the caller owns retry policy and must
// consult Error.Acceptance before resubmitting anything.
type Provider interface {
	Vendor() Vendor
	// Chat performs one non-streaming chat completion.
	Chat(ctx context.Context, req ChatRequest) (ChatResponse, error)
	// ChatStream streams one chat completion. onEvent (may be nil) is
	// called synchronously per delta; returning an error from it aborts
	// the stream. The returned ChatResponse accumulates everything
	// received so far even when err != nil, so the caller can settle
	// partial output and confirmed usage per the design lock.
	ChatStream(ctx context.Context, req ChatRequest, onEvent func(StreamEvent) error) (ChatResponse, error)
	// SubmitImage submits one image job. Synchronous upstreams return
	// Status=succeeded with the images; asynchronous relays return
	// Status=pending/running with a TaskID to poll via QueryImage.
	// A sync caller simply checks Status.
	SubmitImage(ctx context.Context, req ImageRequest) (ImageResult, error)
	// QueryImage polls an asynchronously accepted image job. It is a
	// read: failures are retryable and never imply resubmission.
	QueryImage(ctx context.Context, taskID string) (ImageResult, error)
}

// Role values for Message.Role.
const (
	RoleSystem    = "system"
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleTool      = "tool"
)

// ContentPart is one piece of a multimodal message. Type is "text",
// "image_url" (ImageURL set) or "image_base64" (MediaType + Data set,
// Data without a data: prefix).
type ContentPart struct {
	Type      string `json:"type"`
	Text      string `json:"text,omitempty"`
	ImageURL  string `json:"image_url,omitempty"`
	MediaType string `json:"media_type,omitempty"`
	Data      string `json:"data,omitempty"`
}

// Tool is a function tool offered to the model. Parameters is a JSON
// Schema object; empty means a no-argument object schema.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

// ToolCall is one model-issued tool invocation. Arguments is the raw
// JSON argument string exactly as the upstream produced it.
type ToolCall struct {
	ID        string `json:"id,omitempty"`
	Name      string `json:"name"`
	Arguments string `json:"arguments,omitempty"`
}

// Message is one conversation turn. Use Content for plain text, or Parts
// for multimodal content (Parts wins when both are set). Assistant turns
// may carry ToolCalls; tool-result turns use Role=tool + ToolCallID.
type Message struct {
	Role       string        `json:"role"`
	Content    string        `json:"content,omitempty"`
	Parts      []ContentPart `json:"parts,omitempty"`
	ToolCalls  []ToolCall    `json:"tool_calls,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
	// Name is the tool name for Role=tool turns (Claude tool_result
	// blocks do not need it; some relays do).
	Name string `json:"name,omitempty"`
}

// ToolChoice values for ChatRequest.ToolChoice.
const (
	ToolChoiceAuto     = "auto"
	ToolChoiceNone     = "none"
	ToolChoiceRequired = "required"
)

// ChatRequest is the vendor-neutral chat request. Vendor-specific fields
// that have no neutral equivalent go through Extra (merged into the
// upstream JSON body; it cannot override model/messages/stream/system).
type ChatRequest struct {
	Model    string
	Messages []Message
	// System is a convenience system prompt, prepended to any system
	// messages. Claude sends it as the top-level system field.
	System string
	// MaxTokens caps output tokens. Claude requires it upstream, so the
	// adapter defaults it to 4096 when unset.
	MaxTokens   *int
	Temperature *float64
	TopP        *float64
	Stop        []string
	Tools       []Tool
	// ToolChoice is "", auto, none or required; ToolChoiceName forces
	// one named tool and wins over ToolChoice.
	ToolChoice     string
	ToolChoiceName string
	// ReasoningEffort is "", none, low, medium or high (OpenAI/Grok
	// reasoning_effort; DeepSeek thinking on/off). Claude uses
	// ThinkingBudgetTokens instead.
	ReasoningEffort string
	// ThinkingBudgetTokens enables Claude extended thinking with this
	// budget. Must be < MaxTokens upstream.
	ThinkingBudgetTokens int
	// IdempotencyKey, when set, is sent as the Idempotency-Key header
	// for relays that honour it. Official APIs ignore it.
	IdempotencyKey string
	Extra          map[string]json.RawMessage
}

// Usage is normalised token accounting in DISJOINT buckets: no token is
// counted twice, so billing can price each bucket independently.
//
//   - InputTokens: uncached input tokens.
//   - CacheReadTokens / CacheWriteTokens: prompt-cache reads / writes.
//     (OpenAI/Grok report only cache reads; Claude reports both;
//     DeepSeek cache hits map to CacheReadTokens.)
//   - OutputTokens: visible output, excluding thinking.
//   - ThinkingTokens: reasoning/thinking tokens (OpenAI/Grok/DeepSeek
//     reasoning_tokens, Claude thinking blocks are inside output_tokens
//     upstream and are not split out, so Claude ThinkingTokens stays 0
//     and its thinking is billed as output — see README).
//   - ToolTokens: only when an upstream/relay reports it separately;
//     otherwise tool-call tokens are part of OutputTokens.
//   - ToolCalls: number of tool invocations in the response, for
//     per-call tool pricing.
//   - Images: delivered image count (image calls).
//
// Confirmed is false when the upstream sent no usage (e.g. a stream cut
// before the final usage chunk): the caller must then treat usage as
// unconfirmed / to-reconcile, not as zero-cost.
type Usage struct {
	InputTokens      int64 `json:"input_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
	CacheReadTokens  int64 `json:"cache_read_tokens"`
	CacheWriteTokens int64 `json:"cache_write_tokens"`
	ThinkingTokens   int64 `json:"thinking_tokens"`
	ToolTokens       int64 `json:"tool_tokens"`
	ToolCalls        int   `json:"tool_calls"`
	Images           int   `json:"images"`
	// TotalTokens is the upstream-reported total when present, else the
	// sum of the disjoint buckets.
	TotalTokens int64 `json:"total_tokens"`
	Confirmed   bool  `json:"confirmed"`
	// Raw is the upstream usage object verbatim, for audit/repricing.
	Raw json.RawMessage `json:"raw,omitempty"`
}

// ChatResponse is one completed (or, on stream error, partial) chat
// completion.
type ChatResponse struct {
	ID string
	// Model is the model name the upstream reports having served.
	Model string
	// Content is the visible assistant text. Reasoning is the separate
	// thinking/reasoning text when the vendor exposes it (DeepSeek
	// reasoning_content, Claude thinking blocks).
	Content   string
	Reasoning string
	ToolCalls []ToolCall
	// FinishReason is normalised: stop, length, tool_calls,
	// content_filter, or the raw vendor value when unmapped.
	FinishReason    string
	RawFinishReason string
	Usage           Usage
	// Raw is the full upstream response body (non-streaming only).
	// It may contain user content: do not log it.
	Raw json.RawMessage
}

// StreamEventType values for StreamEvent.Type.
const (
	StreamEventDelta = "delta"
	StreamEventDone  = "done"
)

// StreamEvent is one streaming increment. A final event with
// Type=done carries FinishReason and the confirmed Usage (when the
// upstream sent it). Tool-call fragments are delivered as they arrive
// and also accumulated into the returned ChatResponse.
type StreamEvent struct {
	Type           string
	ContentDelta   string
	ReasoningDelta string
	ToolCallDelta  *ToolCallDelta
	FinishReason   string
	Usage          *Usage
}

// ToolCallDelta is one fragment of a streamed tool call. Index identifies
// the call within the response; ID/Name typically arrive in the first
// fragment, ArgumentsDelta appends thereafter.
type ToolCallDelta struct {
	Index          int
	ID             string
	Name           string
	ArgumentsDelta string
}

// ImageRequest is the vendor-neutral image request. Vendor-specific
// parameters (aspect ratio, seed, negative prompt on relays, ...) go
// through Extra.
type ImageRequest struct {
	Model  string
	Prompt string
	// N is the requested image count; 0 means 1.
	N int
	// Size e.g. "1024x1024". Empty leaves the vendor default.
	Size string
	// Quality / Style / ResponseFormat ("url" or "b64_json") are passed
	// through only when set: some models reject fields they do not
	// support (e.g. gpt-image-1 rejects response_format).
	Quality        string
	Style          string
	ResponseFormat string
	IdempotencyKey string
	Extra          map[string]json.RawMessage
}

// TaskStatus is the state of an image job.
type TaskStatus string

const (
	TaskPending   TaskStatus = "pending"
	TaskRunning   TaskStatus = "running"
	TaskSucceeded TaskStatus = "succeeded"
	TaskFailed    TaskStatus = "failed"
)

// Image is one delivered image: exactly one of URL / B64JSON is set.
type Image struct {
	URL           string `json:"url,omitempty"`
	B64JSON       string `json:"b64_json,omitempty"`
	RevisedPrompt string `json:"revised_prompt,omitempty"`
}

// ImageResult is the outcome of SubmitImage / QueryImage. Billing is by
// len(Images) actually delivered, per the design lock.
type ImageResult struct {
	Status TaskStatus
	// TaskID is the upstream async task id, when the upstream assigned
	// one. Persist it before polling; an accepted job must never be
	// resubmitted.
	TaskID string
	Images []Image
	Usage  Usage
	// FailureReason is set when Status=failed (upstream-reported).
	FailureReason string
	// Raw is the full upstream response body; may contain base64 images.
	Raw json.RawMessage
}
