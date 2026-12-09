package modelhub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"time"

	"gorm.io/gorm"
)

var (
	ErrModelNotFound        = errors.New("model not found for protocol")
	ErrChannelNotConfigured = errors.New("model channel not configured")
	ErrUpstreamUnavailable  = errors.New("upstream unavailable")
)

// ChatMessage is one conversation message in vendor-neutral form.
type ChatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

// ChatRequest is one chat call against a public model. Vendor pins the
// protocol: a model is only called through its own vendor's channels.
type ChatRequest struct {
	PublicModel string
	Vendor      string
	Messages    []ChatMessage
	System      string
	MaxTokens   int
	Temperature *float64
}

// RouteAttempt records one tried route for the call detail log.
type RouteAttempt struct {
	SpecID        int64  `json:"spec_id"`
	ChannelID     int64  `json:"channel_id"`
	UpstreamModel string `json:"upstream_model"`
	Result        string `json:"result"` // success | failed | unknown
	Status        int    `json:"status,omitempty"`
}

// ChatResult is the outcome of ExecuteChat. On failure Route/Pricing/Attempts
// still describe the last tried route so the caller can log the call detail;
// no points are charged by this module.
type ChatResult struct {
	Text       string
	Usage      Usage
	UsageRaw   map[string]any
	Route      Route
	Pricing    ChatPrice
	Attempts   []RouteAttempt
	DurationMS int64
}

const maxChatAttempts = 3

// ExecuteChat picks a route, calls the upstream with the upstream model
// name, and fails over to another channel only when the upstream definitely
// did not accept the request. Unknown outcomes are never resubmitted.
func ExecuteChat(ctx context.Context, db *gorm.DB, in ChatRequest) (ChatResult, error) {
	start := time.Now()
	result := ChatResult{UsageRaw: map[string]any{}}
	var tried []int64
	var lastErr error
	for attempt := 0; attempt < maxChatAttempts; attempt++ {
		route, err := PickRoute(ctx, db, Query{
			AppCode: "chat", PublicModel: in.PublicModel,
			ProviderType: in.Vendor, ExcludeSpecIDs: tried,
		})
		if err != nil {
			if errors.Is(err, ErrNoRoute) {
				if attempt == 0 {
					result.DurationMS = time.Since(start).Milliseconds()
					return result, ErrModelNotFound
				}
				break
			}
			result.DurationMS = time.Since(start).Milliseconds()
			return result, err
		}
		tried = append(tried, route.SpecID)
		result.Route = route
		result.Pricing = routePricing(route)
		secret := ResolveSecret(route.SecretRef)
		if secret == "demo" {
			result.Text = "演示对话回复"
			result.UsageRaw = map[string]any{"prompt_tokens": float64(10), "completion_tokens": float64(5), "total_tokens": float64(15)}
			result.Usage = UsageFromMap(result.UsageRaw)
			result.Attempts = append(result.Attempts, RouteAttempt{SpecID: route.SpecID, ChannelID: route.ChannelID, UpstreamModel: route.UpstreamModel, Result: "success"})
			_ = ReportRouteSuccess(ctx, db, route.SpecID)
			result.DurationMS = time.Since(start).Milliseconds()
			return result, nil
		}
		if secret == "" {
			result.Attempts = append(result.Attempts, RouteAttempt{SpecID: route.SpecID, ChannelID: route.ChannelID, UpstreamModel: route.UpstreamModel, Result: "failed"})
			_ = ReportRouteFailure(ctx, db, route.SpecID)
			lastErr = ErrChannelNotConfigured
			continue
		}
		text, usageRaw, status, accepted, err := callUpstreamChat(ctx, in, route, secret)
		if err == nil {
			result.Text, result.UsageRaw = text, usageRaw
			result.Usage = UsageFromMap(usageRaw)
			result.Attempts = append(result.Attempts, RouteAttempt{SpecID: route.SpecID, ChannelID: route.ChannelID, UpstreamModel: route.UpstreamModel, Result: "success", Status: status})
			_ = ReportRouteSuccess(ctx, db, route.SpecID)
			result.DurationMS = time.Since(start).Milliseconds()
			return result, nil
		}
		outcome := "failed"
		if accepted {
			outcome = "unknown"
		}
		result.Attempts = append(result.Attempts, RouteAttempt{SpecID: route.SpecID, ChannelID: route.ChannelID, UpstreamModel: route.UpstreamModel, Result: outcome, Status: status})
		_ = ReportRouteFailure(ctx, db, route.SpecID)
		lastErr = err
		if accepted {
			break // may have been accepted upstream: never resubmit elsewhere
		}
	}
	result.DurationMS = time.Since(start).Milliseconds()
	if lastErr == nil {
		lastErr = ErrUpstreamUnavailable
	}
	return result, lastErr
}

// callUpstreamChat performs one upstream call. accepted=true means the
// request may have been processed (timeout, unstructured 5xx) and must not
// be retried on another channel.
func callUpstreamChat(ctx context.Context, in ChatRequest, route Route, secret string) (text string, usage map[string]any, status int, accepted bool, err error) {
	body, url, headers := buildUpstreamChat(in, route, secret)
	req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if reqErr != nil {
		return "", nil, 0, false, ErrUpstreamUnavailable
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	req.Header.Set("User-Agent", "agiadmin-saas/1.0")
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 120 * time.Second}
	resp, doErr := client.Do(req)
	if doErr != nil {
		return "", nil, 0, !isPreSendFailure(doErr), ErrUpstreamUnavailable
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		// 429 and other 4xx are explicit rejections; 408 and 5xx may have
		// been processed upstream.
		accepted = resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode >= 500
		return "", nil, resp.StatusCode, accepted, &UpstreamError{Status: resp.StatusCode}
	}
	text, usage = parseUpstreamChat(in.Vendor, raw)
	return text, usage, resp.StatusCode, false, nil
}

func isPreSendFailure(err error) bool {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true
	}
	return errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.EHOSTUNREACH) ||
		errors.Is(err, syscall.ENETUNREACH)
}

func buildUpstreamChat(in ChatRequest, route Route, secret string) ([]byte, string, map[string]string) {
	endpoint := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(route.Endpoint), "/"), "/v1")
	if in.Vendor == "claude" {
		maxTokens := in.MaxTokens
		if maxTokens <= 0 {
			maxTokens = 1024
		}
		payload := map[string]any{"model": route.UpstreamModel, "max_tokens": maxTokens, "messages": in.Messages}
		if in.System != "" {
			payload["system"] = in.System
		}
		body, _ := json.Marshal(payload)
		return body, endpoint + "/v1/messages", map[string]string{"x-api-key": secret, "anthropic-version": "2023-06-01"}
	}
	payload := map[string]any{"model": route.UpstreamModel, "messages": in.Messages, "stream": false}
	if in.MaxTokens > 0 {
		payload["max_tokens"] = in.MaxTokens
	}
	if in.Temperature != nil {
		payload["temperature"] = *in.Temperature
	}
	body, _ := json.Marshal(payload)
	return body, endpoint + "/v1/chat/completions", map[string]string{"Authorization": "Bearer " + secret}
}

func parseUpstreamChat(vendor string, raw []byte) (string, map[string]any) {
	var value map[string]any
	_ = json.Unmarshal(raw, &value)
	usage := map[string]any{}
	if rawUsage, ok := value["usage"].(map[string]any); ok {
		usage = rawUsage
	}
	if vendor == "claude" {
		var sb strings.Builder
		if blocks, ok := value["content"].([]any); ok {
			for _, block := range blocks {
				if item, ok := block.(map[string]any); ok {
					sb.WriteString(fmt.Sprint(item["text"]))
				}
			}
		}
		return sb.String(), usage
	}
	if choices, ok := value["choices"].([]any); ok && len(choices) > 0 {
		if choice, ok := choices[0].(map[string]any); ok {
			if message, ok := choice["message"].(map[string]any); ok {
				return fmt.Sprint(message["content"]), usage
			}
		}
	}
	return "", usage
}
