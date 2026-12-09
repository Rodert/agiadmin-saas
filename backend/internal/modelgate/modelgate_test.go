package modelgate

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type captured struct {
	path   string
	header http.Header
	body   map[string]any
	raw    []byte
}

func serve(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, c *captured)) (*httptest.Server, *captured) {
	t.Helper()
	c := &captured{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.path = r.URL.Path
		c.header = r.Header.Clone()
		c.raw, _ = io.ReadAll(r.Body)
		_ = json.Unmarshal(c.raw, &c.body)
		handler(w, r, c)
	}))
	t.Cleanup(srv.Close)
	return srv, c
}

func mustNew(t *testing.T, cfg Config) Provider {
	t.Helper()
	p, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return p
}

func intp(i int) *int { return &i }

func TestOpenAIChatRequestAndUsage(t *testing.T) {
	srv, c := serve(t, func(w http.ResponseWriter, r *http.Request, c *captured) {
		fmt.Fprint(w, `{"id":"chatcmpl-1","model":"gpt-x","choices":[{"message":{"content":"hi","tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"SF\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":100,"completion_tokens":40,"total_tokens":140,"prompt_tokens_details":{"cached_tokens":30},"completion_tokens_details":{"reasoning_tokens":15}}}`)
	})
	p := mustNew(t, Config{Vendor: VendorOpenAI, BaseURL: srv.URL + "/v1", APIKey: "sk-test"})
	resp, err := p.Chat(context.Background(), ChatRequest{
		Model:  "gpt-x",
		System: "be brief",
		Messages: []Message{
			{Role: RoleUser, Content: "weather?"},
			{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "call_0", Name: "noop", Arguments: "{}"}}},
			{Role: RoleTool, ToolCallID: "call_0", Content: "ok"},
		},
		Tools:           []Tool{{Name: "get_weather", Parameters: json.RawMessage(`{"type":"object"}`)}},
		ReasoningEffort: "high",
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.path != "/v1/chat/completions" {
		t.Errorf("path = %s", c.path)
	}
	if got := c.header.Get("Authorization"); got != "Bearer sk-test" {
		t.Errorf("auth = %q", got)
	}
	msgs := c.body["messages"].([]any)
	if msgs[0].(map[string]any)["role"] != "system" || len(msgs) != 4 {
		t.Errorf("messages = %v", msgs)
	}
	if c.body["reasoning_effort"] != "high" {
		t.Errorf("reasoning_effort = %v", c.body["reasoning_effort"])
	}
	if resp.Content != "hi" || resp.FinishReason != "tool_calls" || len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "get_weather" {
		t.Errorf("resp = %+v", resp)
	}
	u := resp.Usage
	// Disjoint buckets: input 100-30 cached, output 40-15 thinking.
	if u.InputTokens != 70 || u.CacheReadTokens != 30 || u.OutputTokens != 25 || u.ThinkingTokens != 15 || u.TotalTokens != 140 || !u.Confirmed || u.ToolCalls != 1 {
		t.Errorf("usage = %+v", u)
	}
}

func TestDeepSeekCacheAndReasoning(t *testing.T) {
	srv, c := serve(t, func(w http.ResponseWriter, r *http.Request, c *captured) {
		fmt.Fprint(w, `{"id":"d1","model":"deepseek-reasoner","choices":[{"message":{"content":"answer","reasoning_content":"thinking..."},"finish_reason":"stop"}],"usage":{"prompt_tokens":50,"completion_tokens":20,"total_tokens":70,"prompt_cache_hit_tokens":40,"prompt_cache_miss_tokens":10,"completion_tokens_details":{"reasoning_tokens":12}}}`)
	})
	// Base URL without /v1: adapter must insert it.
	p := mustNew(t, Config{Vendor: VendorDeepSeek, BaseURL: srv.URL, APIKey: "k"})
	resp, err := p.Chat(context.Background(), ChatRequest{
		Model:           "deepseek-reasoner",
		Messages:        []Message{{Role: RoleUser, Content: "q"}},
		ReasoningEffort: "medium",
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.path != "/v1/chat/completions" {
		t.Errorf("path = %s", c.path)
	}
	if _, ok := c.body["thinking"]; !ok {
		t.Errorf("deepseek thinking toggle missing: %v", c.body)
	}
	if resp.Reasoning != "thinking..." {
		t.Errorf("reasoning = %q", resp.Reasoning)
	}
	u := resp.Usage
	if u.InputTokens != 10 || u.CacheReadTokens != 40 || u.OutputTokens != 8 || u.ThinkingTokens != 12 {
		t.Errorf("usage = %+v", u)
	}
	// DeepSeek has no image endpoint.
	if _, err := p.SubmitImage(context.Background(), ImageRequest{Model: "m", Prompt: "p"}); err == nil {
		t.Error("expected unsupported image error")
	} else if e, _ := AsError(err); e.Kind != KindUnsupported || e.Acceptance != AcceptanceNotAccepted || e.Retryable {
		t.Errorf("image error = %+v", e)
	}
}

func TestClaudeChatRequestAndUsage(t *testing.T) {
	srv, c := serve(t, func(w http.ResponseWriter, r *http.Request, c *captured) {
		fmt.Fprint(w, `{"id":"msg_1","model":"claude-x","content":[{"type":"thinking","thinking":"hmm"},{"type":"text","text":"hello"},{"type":"tool_use","id":"toolu_1","name":"search","input":{"q":"go"}}],"stop_reason":"tool_use","usage":{"input_tokens":80,"output_tokens":25,"cache_creation_input_tokens":10,"cache_read_input_tokens":60}}`)
	})
	p := mustNew(t, Config{Vendor: VendorClaude, BaseURL: srv.URL, APIKey: "sk-ant"})
	resp, err := p.Chat(context.Background(), ChatRequest{
		Model:  "claude-x",
		System: "sys",
		Messages: []Message{
			{Role: RoleUser, Parts: []ContentPart{{Type: "text", Text: "look"}, {Type: "image_base64", MediaType: "image/jpeg", Data: "AAAA"}}},
			{Role: RoleTool, ToolCallID: "toolu_0", Content: "result"},
		},
		Tools:                []Tool{{Name: "search"}},
		ToolChoiceName:       "search",
		ThinkingBudgetTokens: 1024,
		MaxTokens:            intp(2048),
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.path != "/v1/messages" {
		t.Errorf("path = %s", c.path)
	}
	if c.header.Get("x-api-key") != "sk-ant" || c.header.Get("anthropic-version") == "" || c.header.Get("Authorization") != "" {
		t.Errorf("headers = %v", c.header)
	}
	if c.body["system"] != "sys" || c.body["max_tokens"] != float64(2048) {
		t.Errorf("body = %v", c.body)
	}
	msgs := c.body["messages"].([]any)
	toolResult := msgs[1].(map[string]any)["content"].([]any)[0].(map[string]any)
	if toolResult["type"] != "tool_result" || toolResult["tool_use_id"] != "toolu_0" {
		t.Errorf("tool result block = %v", toolResult)
	}
	if resp.Content != "hello" || resp.Reasoning != "hmm" || resp.FinishReason != "tool_calls" ||
		len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Arguments != `{"q":"go"}` {
		t.Errorf("resp = %+v", resp)
	}
	u := resp.Usage
	if u.InputTokens != 80 || u.CacheReadTokens != 60 || u.CacheWriteTokens != 10 || u.OutputTokens != 25 || u.TotalTokens != 175 {
		t.Errorf("usage = %+v", u)
	}
	if _, err := p.SubmitImage(context.Background(), ImageRequest{Model: "m", Prompt: "p"}); err == nil {
		t.Error("claude image should be unsupported")
	}
}

func TestOpenAIStreamAccumulates(t *testing.T) {
	srv, c := serve(t, func(w http.ResponseWriter, r *http.Request, c *captured) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"s1\",\"model\":\"gpt-x\",\"choices\":[{\"delta\":{\"content\":\"Hel\"},\"finish_reason\":null}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"lo\",\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"function\":{\"name\":\"f\",\"arguments\":\"{\\\"a\\\"\"}}]},\"finish_reason\":null}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\":1}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5,\"total_tokens\":15}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
	p := mustNew(t, Config{Vendor: VendorGrok, BaseURL: srv.URL + "/v1", APIKey: "k"})
	var deltas []string
	var done *StreamEvent
	resp, err := p.ChatStream(context.Background(), ChatRequest{
		Model: "grok-x", Messages: []Message{{Role: RoleUser, Content: "hi"}},
	}, func(ev StreamEvent) error {
		if ev.ContentDelta != "" {
			deltas = append(deltas, ev.ContentDelta)
		}
		if ev.Type == StreamEventDone {
			e := ev
			done = &e
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.body["stream"] != true {
		t.Errorf("stream flag missing: %v", c.body)
	}
	if resp.Content != "Hello" || strings.Join(deltas, "") != "Hello" {
		t.Errorf("content = %q deltas = %v", resp.Content, deltas)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Arguments != `{"a":1}` || resp.ToolCalls[0].ID != "call_1" {
		t.Errorf("tool calls = %+v", resp.ToolCalls)
	}
	if !resp.Usage.Confirmed || resp.Usage.InputTokens != 10 || resp.FinishReason != "tool_calls" {
		t.Errorf("usage/finish = %+v %q", resp.Usage, resp.FinishReason)
	}
	if done == nil || done.Usage == nil || !done.Usage.Confirmed {
		t.Errorf("done event = %+v", done)
	}
}

func TestClaudeStreamAccumulates(t *testing.T) {
	srv, _ := serve(t, func(w http.ResponseWriter, r *http.Request, c *captured) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"model\":\"claude-x\",\"usage\":{\"input_tokens\":30,\"output_tokens\":1,\"cache_read_input_tokens\":20}}}\n\n")
		fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"hm\"}}\n\n")
		fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hi\"}}\n\n")
		fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":2,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_9\",\"name\":\"search\"}}\n\n")
		fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":2,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"q\\\":\\\"x\\\"}\"}}\n\n")
		fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":42}}\n\n")
		fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	})
	p := mustNew(t, Config{Vendor: VendorClaude, BaseURL: srv.URL + "/v1", APIKey: "k"})
	resp, err := p.ChatStream(context.Background(), ChatRequest{
		Model: "claude-x", Messages: []Message{{Role: RoleUser, Content: "hi"}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Content != "Hi" || resp.Reasoning != "hm" || resp.FinishReason != "tool_calls" {
		t.Errorf("resp = %+v", resp)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Arguments != `{"q":"x"}` {
		t.Errorf("tool calls = %+v", resp.ToolCalls)
	}
	u := resp.Usage
	if !u.Confirmed || u.InputTokens != 30 || u.CacheReadTokens != 20 || u.OutputTokens != 42 {
		t.Errorf("usage = %+v", u)
	}
}

func TestStreamMidErrorKeepsPartialAndAccepted(t *testing.T) {
	srv, _ := serve(t, func(w http.ResponseWriter, r *http.Request, c *captured) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"error\":{\"message\":\"boom\",\"code\":\"server_error\"}}\n\n")
	})
	p := mustNew(t, Config{Vendor: VendorOpenAI, BaseURL: srv.URL, APIKey: "k"})
	resp, err := p.ChatStream(context.Background(), ChatRequest{
		Model: "m", Messages: []Message{{Role: RoleUser, Content: "hi"}},
	}, nil)
	if err == nil {
		t.Fatal("expected stream error")
	}
	if resp.Content != "partial" || resp.Usage.Confirmed {
		t.Errorf("partial resp = %+v", resp)
	}
	if AcceptanceOf(err) != AcceptanceAccepted || IsRetryable(err) {
		t.Errorf("classification = %v", err)
	}
}

func TestImageSyncAndAsyncQuery(t *testing.T) {
	var queryPath string
	srv, c := serve(t, func(w http.ResponseWriter, r *http.Request, c *captured) {
		if r.Method == http.MethodGet {
			queryPath = r.URL.Path
			fmt.Fprint(w, `{"task_id":"task_9","status":"succeeded","data":[{"url":"https://img.example/a.png"}]}`)
			return
		}
		if strings.Contains(string(c.raw), "async-cat") {
			fmt.Fprint(w, `{"task_id":"task_9","status":"processing"}`)
			return
		}
		fmt.Fprint(w, `{"created":1,"data":[{"url":"https://img.example/1.png","revised_prompt":"a cat"},{"b64_json":"AAAA"}],"usage":{"input_tokens":12,"output_tokens":34,"total_tokens":46}}`)
	})
	p := mustNew(t, Config{Vendor: VendorOpenAI, BaseURL: srv.URL + "/v1", APIKey: "k"})

	sync, err := p.SubmitImage(context.Background(), ImageRequest{Model: "gpt-image-x", Prompt: "cat", N: 2, Size: "1024x1024"})
	if err != nil {
		t.Fatal(err)
	}
	if c.path != "/v1/images/generations" || sync.Status != TaskSucceeded || len(sync.Images) != 2 || sync.Usage.Images != 2 || !sync.Usage.Confirmed {
		t.Errorf("sync = %+v path=%s", sync, c.path)
	}

	pending, err := p.SubmitImage(context.Background(), ImageRequest{Model: "gpt-image-x", Prompt: "async-cat"})
	if err != nil {
		t.Fatal(err)
	}
	if pending.Status != TaskRunning || pending.TaskID != "task_9" {
		t.Errorf("pending = %+v", pending)
	}
	done, err := p.QueryImage(context.Background(), pending.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if queryPath != "/v1/images/generations/task_9" || done.Status != TaskSucceeded || len(done.Images) != 1 {
		t.Errorf("done = %+v queryPath=%s", done, queryPath)
	}
}

func TestImageFailedStatusIsResultNotError(t *testing.T) {
	srv, _ := serve(t, func(w http.ResponseWriter, r *http.Request, c *captured) {
		fmt.Fprint(w, `{"task_id":"t1","status":"failed","error":{"message":"content rejected"}}`)
	})
	p := mustNew(t, Config{Vendor: VendorGrok, BaseURL: srv.URL, APIKey: "k"})
	res, err := p.SubmitImage(context.Background(), ImageRequest{Model: "grok-image", Prompt: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != TaskFailed || res.FailureReason != "content rejected" {
		t.Errorf("res = %+v", res)
	}
}

func TestErrorClassification(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		kind       ErrorKind
		acceptance Acceptance
		retryable  bool
	}{
		{"rate limit structured", 429, `{"error":{"message":"slow down","code":"rate_limit"}}`, KindRateLimit, AcceptanceNotAccepted, true},
		{"bad request", 400, `{"error":{"message":"bad model","code":"invalid"}}`, KindUpstream, AcceptanceNotAccepted, false},
		{"auth", 401, `{"error":{"message":"bad key"}}`, KindAuth, AcceptanceNotAccepted, false},
		{"structured 500", 500, `{"error":{"message":"overloaded","type":"overloaded_error"}}`, KindUpstream, AcceptanceNotAccepted, true},
		{"unstructured 502", 502, `<html>Bad Gateway</html>`, KindUpstream, AcceptanceUnknown, false},
		{"gateway timeout", 408, `{"error":{"message":"timeout"}}`, KindTimeout, AcceptanceUnknown, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := serve(t, func(w http.ResponseWriter, r *http.Request, c *captured) {
				w.Header().Set("x-request-id", "req_123")
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			})
			p := mustNew(t, Config{Vendor: VendorOpenAI, BaseURL: srv.URL, APIKey: "k"})
			_, err := p.Chat(context.Background(), ChatRequest{Model: "m", Messages: []Message{{Role: RoleUser, Content: "hi"}}})
			e, ok := AsError(err)
			if !ok {
				t.Fatalf("err = %v", err)
			}
			if e.Kind != tc.kind || e.Acceptance != tc.acceptance || e.Retryable != tc.retryable || e.StatusCode != tc.status || e.RequestID != "req_123" {
				t.Errorf("error = %+v", e)
			}
		})
	}
}

func TestTimeoutIsUnknownNotRetryable(t *testing.T) {
	srv, _ := serve(t, func(w http.ResponseWriter, r *http.Request, c *captured) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	})
	p := mustNew(t, Config{Vendor: VendorOpenAI, BaseURL: srv.URL, APIKey: "k", Timeout: 30 * time.Millisecond})
	_, err := p.SubmitImage(context.Background(), ImageRequest{Model: "m", Prompt: "cat"})
	e, ok := AsError(err)
	if !ok || e.Kind != KindTimeout || e.Acceptance != AcceptanceUnknown || e.Retryable {
		t.Errorf("err = %v", err)
	}
}

func TestConnectionRefusedIsNotAcceptedRetryable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close() // nothing listens now: connection refused, provably pre-send
	p := mustNew(t, Config{Vendor: VendorOpenAI, BaseURL: url, APIKey: "k"})
	_, err := p.Chat(context.Background(), ChatRequest{Model: "m", Messages: []Message{{Role: RoleUser, Content: "hi"}}})
	e, ok := AsError(err)
	if !ok || e.Acceptance != AcceptanceNotAccepted || !e.Retryable {
		t.Errorf("err = %v", err)
	}
}

func TestQueryErrorIsAcceptedAndRetryable(t *testing.T) {
	srv, _ := serve(t, func(w http.ResponseWriter, r *http.Request, c *captured) {
		w.WriteHeader(http.StatusBadGateway)
		fmt.Fprint(w, `<html>Bad Gateway</html>`)
	})
	p := mustNew(t, Config{Vendor: VendorOpenAI, BaseURL: srv.URL, APIKey: "k"})
	_, err := p.QueryImage(context.Background(), "task_1")
	e, ok := AsError(err)
	if !ok || e.Acceptance != AcceptanceAccepted || !e.Retryable {
		t.Errorf("err = %v", err)
	}
}

func TestValidationAndExtra(t *testing.T) {
	srv, c := serve(t, func(w http.ResponseWriter, r *http.Request, c *captured) {
		fmt.Fprint(w, `{"id":"1","model":"m","choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	})
	p := mustNew(t, Config{Vendor: VendorOpenAI, BaseURL: srv.URL, APIKey: "k"})
	if _, err := p.Chat(context.Background(), ChatRequest{Messages: []Message{{Role: RoleUser, Content: "x"}}}); err == nil {
		t.Error("missing model should fail validation")
	}
	if c.path != "" {
		t.Error("validation failure must not hit the network")
	}
	// Extra merges, but cannot override structural fields.
	if _, err := p.Chat(context.Background(), ChatRequest{
		Model: "m", Messages: []Message{{Role: RoleUser, Content: "x"}},
		Extra: map[string]json.RawMessage{"seed": json.RawMessage(`7`)},
	}); err != nil {
		t.Fatal(err)
	}
	if c.body["seed"] != float64(7) {
		t.Errorf("extra not merged: %v", c.body)
	}
	if _, err := p.Chat(context.Background(), ChatRequest{
		Model: "m", Messages: []Message{{Role: RoleUser, Content: "x"}},
		Extra: map[string]json.RawMessage{"model": json.RawMessage(`"other"`)},
	}); err == nil {
		t.Error("extra overriding model should fail")
	}
	if _, err := New(Config{Vendor: "gemini"}); err == nil {
		t.Error("unknown vendor should fail")
	}
	if _, err := New(Config{Vendor: VendorOpenAI, BaseURL: "ftp://x"}); err == nil {
		t.Error("bad base URL should fail")
	}
}
