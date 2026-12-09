package modelgate

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
)

const defaultMaxResponseBytes = 64 << 20

// base is the shared transport for all adapters.
type base struct {
	cfg     Config
	baseURL string // normalised: no trailing slash
	client  *http.Client
}

// New builds the Provider for cfg.Vendor. Official and relay channels
// differ only in BaseURL/APIKey.
func New(cfg Config) (Provider, error) {
	if !cfg.Vendor.Valid() {
		return nil, invalidError(cfg.Vendor, "unknown vendor %q", cfg.Vendor)
	}
	raw := strings.TrimSpace(cfg.BaseURL)
	if raw == "" {
		raw = cfg.Vendor.DefaultBaseURL()
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, invalidError(cfg.Vendor, "invalid base URL %q", raw)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, invalidError(cfg.Vendor, "base URL must not contain query or fragment")
	}
	b := &base{
		cfg:     cfg,
		baseURL: strings.TrimRight(raw, "/"),
		client:  cfg.HTTPClient,
	}
	if b.client == nil {
		b.client = http.DefaultClient
	}
	if cfg.Vendor == VendorClaude {
		return &claudeProvider{base: b}, nil
	}
	return &openAIProvider{base: b}, nil
}

func (b *base) Vendor() Vendor { return b.cfg.Vendor }

// endpoint joins an API path such as "/chat/completions" onto the base
// URL. The base may already end in /v1; the path is then appended
// directly, otherwise /v1 is inserted. A path that itself starts with
// /v1/ (async query templates) is de-duplicated the same way.
func (b *base) endpoint(path string) string {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	if strings.HasSuffix(b.baseURL, "/v1") {
		return b.baseURL + strings.TrimPrefix(path, "/v1")
	}
	if strings.HasPrefix(path, "/v1/") || path == "/v1" {
		return b.baseURL + path
	}
	return b.baseURL + "/v1" + path
}

func (b *base) withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if b.cfg.Timeout > 0 {
		return context.WithTimeout(ctx, b.cfg.Timeout)
	}
	return ctx, func() {}
}

func (b *base) maxBytes() int64 {
	if b.cfg.MaxResponseBytes > 0 {
		return b.cfg.MaxResponseBytes
	}
	return defaultMaxResponseBytes
}

// newRequest builds an authenticated request. body may be nil (GET).
func (b *base) newRequest(ctx context.Context, method, path string, body []byte, idempotencyKey string, stream bool) (*http.Request, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, b.endpoint(path), rdr)
	if err != nil {
		return nil, invalidError(b.cfg.Vendor, "build request: %v", err)
	}
	for k, v := range b.cfg.Headers {
		req.Header.Set(k, v)
	}
	if body != nil {
		req.Header.Set("User-Agent", "agiadmin-saas/1.0")
		req.Header.Set("Content-Type", "application/json")
	}
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	} else {
		req.Header.Set("Accept", "application/json")
	}
	if b.cfg.APIKey != "" {
		if b.cfg.Vendor == VendorClaude {
			req.Header.Set("x-api-key", b.cfg.APIKey)
			req.Header.Del("Authorization")
		} else {
			req.Header.Set("Authorization", "Bearer "+b.cfg.APIKey)
		}
	}
	if b.cfg.Vendor == VendorClaude {
		v := b.cfg.AnthropicVersion
		if v == "" {
			v = "2023-06-01"
		}
		req.Header.Set("anthropic-version", v)
	}
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	return req, nil
}

// callKind distinguishes submits (resubmission can double-bill) from
// queries (idempotent reads) for error classification.
type callKind int

const (
	callSubmit callKind = iota
	callQuery
)

// doJSON performs one request and returns the raw body on HTTP 2xx.
// Failures are classified *Error values.
func (b *base) doJSON(ctx context.Context, method, path string, payload any, idempotencyKey string, kind callKind) (json.RawMessage, error) {
	var body []byte
	if payload != nil {
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			return nil, invalidError(b.cfg.Vendor, "encode request: %v", err)
		}
	}
	req, err := b.newRequest(ctx, method, path, body, idempotencyKey, false)
	if err != nil {
		return nil, err
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, b.transportError(ctx, err, kind)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, b.maxBytes()+1))
	if err != nil {
		return nil, b.readError(ctx, err, kind)
	}
	if int64(len(data)) > b.maxBytes() {
		return nil, &Error{
			Kind:       KindDecode,
			Acceptance: acceptanceFor(kind, AcceptanceUnknown),
			Vendor:     b.cfg.Vendor,
			StatusCode: resp.StatusCode,
			Message:    "response body exceeds size limit",
			RequestID:  requestIDOf(resp.Header),
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, b.httpError(resp.StatusCode, data, resp.Header, kind)
	}
	return json.RawMessage(data), nil
}

// acceptanceFor maps a submit-side acceptance onto a query call: a query
// only exists for an already-accepted job.
func acceptanceFor(kind callKind, submit Acceptance) Acceptance {
	if kind == callQuery {
		return AcceptanceAccepted
	}
	return submit
}

// transportError classifies a failure with no HTTP response. Only
// failures that provably happened before the request could reach the
// upstream (DNS, connection refused, TLS handshake to a wrong host is
// NOT provable and stays Unknown) are NotAccepted; everything after
// sending is Unknown because the upstream may have accepted and billed.
func (b *base) transportError(ctx context.Context, err error, kind callKind) *Error {
	e := &Error{Vendor: b.cfg.Vendor, Err: err}
	switch {
	case errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled):
		e.Kind = KindCanceled
		e.Acceptance = acceptanceFor(kind, AcceptanceUnknown)
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) || isTimeout(err):
		e.Kind = KindTimeout
		e.Acceptance = acceptanceFor(kind, AcceptanceUnknown)
		e.Retryable = kind == callQuery
	case isPreSendFailure(err):
		e.Kind = KindNetwork
		e.Acceptance = acceptanceFor(kind, AcceptanceNotAccepted)
		e.Retryable = true
	default:
		e.Kind = KindNetwork
		e.Acceptance = acceptanceFor(kind, AcceptanceUnknown)
		e.Retryable = kind == callQuery
	}
	return e
}

func (b *base) readError(ctx context.Context, err error, kind callKind) *Error {
	// Headers arrived, so for a submit the upstream saw the request.
	e := b.transportError(ctx, err, kind)
	if kind == callSubmit && e.Kind == KindNetwork {
		e.Acceptance = AcceptanceUnknown
		e.Retryable = false
	}
	return e
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// isPreSendFailure reports transport errors where no bytes could have
// been processed upstream: DNS resolution and refused/unreachable
// connections.
func isPreSendFailure(err error) bool {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true
	}
	return errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.EHOSTUNREACH) ||
		errors.Is(err, syscall.ENETUNREACH)
}

// upstreamErrorBody covers the error shapes of all four vendors:
// OpenAI/Grok/DeepSeek {"error":{message,type,code}} and Claude
// {"type":"error","error":{type,message}}; relays sometimes flatten to
// {"message":...,"code":...}.
type upstreamErrorBody struct {
	Error *struct {
		Message string          `json:"message"`
		Type    string          `json:"type"`
		Code    json.RawMessage `json:"code"`
	} `json:"error"`
	Message string          `json:"message"`
	Code    json.RawMessage `json:"code"`
}

func (u *upstreamErrorBody) message() string {
	if u.Error != nil && u.Error.Message != "" {
		return u.Error.Message
	}
	return u.Message
}

func (u *upstreamErrorBody) code() string {
	raw := u.Code
	if u.Error != nil {
		if len(u.Error.Code) > 0 {
			raw = u.Error.Code
		} else if u.Error.Type != "" {
			return u.Error.Type
		}
	}
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return strings.TrimSpace(string(raw))
}

func (u *upstreamErrorBody) structured() bool {
	return u.message() != "" || u.code() != ""
}

// httpError classifies a non-2xx response. A structured vendor error is
// an explicit rejection: NotAccepted. An unstructured 5xx (gateway HTML
// from a relay/CDN) proves nothing about acceptance: Unknown. 408 is a
// gateway timeout: Unknown. Query calls are reads: always Accepted
// (the job exists) and retryable on 429/5xx.
func (b *base) httpError(status int, data []byte, header http.Header, kind callKind) *Error {
	var body upstreamErrorBody
	_ = json.Unmarshal(data, &body)
	e := &Error{
		Vendor:     b.cfg.Vendor,
		StatusCode: status,
		Code:       body.code(),
		Message:    truncate(body.message(), 512),
		RequestID:  requestIDOf(header),
	}
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		e.Kind = KindAuth
	case status == http.StatusTooManyRequests:
		e.Kind = KindRateLimit
	case status == http.StatusNotFound:
		e.Kind = KindNotFound
	case status >= 400 && status < 500:
		e.Kind = KindUpstream
	default:
		e.Kind = KindUpstream
	}
	if kind == callQuery {
		e.Acceptance = AcceptanceAccepted
		e.Retryable = status == http.StatusTooManyRequests || status >= 500
		return e
	}
	switch {
	case status == http.StatusRequestTimeout:
		e.Kind = KindTimeout
		e.Acceptance = AcceptanceUnknown
	case status >= 500 && !body.structured():
		e.Acceptance = AcceptanceUnknown
	default:
		e.Acceptance = AcceptanceNotAccepted
		e.Retryable = status == http.StatusTooManyRequests || status >= 500
	}
	return e
}

func requestIDOf(h http.Header) string {
	for _, k := range []string{"x-request-id", "request-id", "x-amzn-requestid"} {
		if v := h.Get(k); v != "" {
			return v
		}
	}
	return ""
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// sseEvent is one Server-Sent Event.
type sseEvent struct {
	Event string
	Data  string
}

// scanSSE reads SSE events until EOF, invoking fn per event. Returning
// an error from fn stops the scan and propagates it verbatim.
func scanSSE(r io.Reader, fn func(sseEvent) error) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	var ev sseEvent
	var data strings.Builder
	flush := func() error {
		if data.Len() == 0 && ev.Event == "" {
			return nil
		}
		ev.Data = strings.TrimSuffix(data.String(), "\n")
		err := fn(ev)
		ev = sseEvent{}
		data.Reset()
		return err
	}
	for sc.Scan() {
		line := strings.TrimSuffix(sc.Text(), "\r")
		switch {
		case line == "":
			if err := flush(); err != nil {
				return err
			}
		case strings.HasPrefix(line, ":"):
			// comment / keep-alive
		case strings.HasPrefix(line, "event:"):
			ev.Event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
			data.WriteByte('\n')
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return flush()
}

// mergeExtra merges caller Extra fields into a request body map. Reserved
// keys (the protocol's structural fields) cannot be overridden.
func mergeExtra(body map[string]any, extra map[string]json.RawMessage) error {
	for k, v := range extra {
		switch k {
		case "model", "messages", "stream", "system", "prompt":
			return fmt.Errorf("extra field %q is reserved", k)
		}
		if !json.Valid(v) {
			return fmt.Errorf("extra field %q is not valid JSON", k)
		}
		body[k] = v
	}
	return nil
}

func validateChat(vendor Vendor, req ChatRequest) error {
	if strings.TrimSpace(req.Model) == "" {
		return invalidError(vendor, "model is required")
	}
	if len(req.Messages) == 0 && req.System == "" {
		return invalidError(vendor, "at least one message is required")
	}
	for i, m := range req.Messages {
		switch m.Role {
		case RoleSystem, RoleUser, RoleAssistant, RoleTool:
		default:
			return invalidError(vendor, "message %d has invalid role %q", i, m.Role)
		}
		if m.Role == RoleTool && m.ToolCallID == "" {
			return invalidError(vendor, "message %d is a tool result without tool_call_id", i)
		}
	}
	return nil
}

func validateImage(vendor Vendor, req ImageRequest) error {
	if strings.TrimSpace(req.Model) == "" {
		return invalidError(vendor, "model is required")
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return invalidError(vendor, "prompt is required")
	}
	if req.N < 0 || req.N > 100 {
		return invalidError(vendor, "n must be between 1 and 100")
	}
	return nil
}
