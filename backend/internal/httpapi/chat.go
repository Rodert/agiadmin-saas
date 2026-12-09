package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"agiadmin/backend/internal/billing"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type chatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}
type chatInput struct {
	Model          string        `json:"model"`
	Messages       []chatMessage `json:"messages"`
	Stream         bool          `json:"stream"`
	MaxTokens      int           `json:"max_tokens"`
	Temperature    *float64      `json:"temperature,omitempty"`
	System         string        `json:"system,omitempty"`
	ConversationID int64         `json:"conversation_id,omitempty"`
}

// chatCompletions serves OpenAI/Grok/DeepSeek-style and Claude-style entry
// points. A model may only be called through its own vendor protocol.
func (s *server) chatCompletions(w http.ResponseWriter, r *http.Request) {
	user, key, err := s.currentOrAPIKeyScope(r, "chat")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	body, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	var in chatInput
	if json.Unmarshal(body, &in) != nil || in.Model == "" || len(in.Messages) == 0 {
		s.fail(w, r, billing.ErrInput)
		return
	}
	vendor := vendorForPath(r.URL.Path, in.Model)
	if !protocolAllows(r.URL.Path, vendor) {
		reply(w, 404, map[string]string{"error": "model_not_found_for_protocol"})
		return
	}
	var spec struct {
		ID, ChannelID                                                        int64
		Vendor, Endpoint, SecretRef, PriceJSON, DefaultSupply, DefaultRetail string
	}
	err = s.db.WithContext(r.Context()).Table("channel_spec s").Select("s.id,s.channel_id,c.vendor,c.endpoint,c.secret_ref,COALESCE(s.price_json,'{}') AS price_json,s.default_supply,s.default_retail").
		Joins("JOIN channel c ON c.id=s.channel_id").Where("s.model=? AND s.capability='chat' AND s.status='active' AND c.status='active' AND c.vendor=?", in.Model, vendor).Take(&spec).Error
	if err != nil {
		reply(w, 404, map[string]string{"error": "model_not_found_for_protocol"})
		return
	}
	// Supply coverage + user balance precheck; failure deducts nothing.
	var tenantPts, userPts string
	s.db.WithContext(r.Context()).Raw(`SELECT available_points FROM tenant WHERE id=?`, user.TenantID).Scan(&tenantPts)
	s.db.WithContext(r.Context()).Raw(`SELECT available_points FROM user WHERE tenant_id=? AND id=?`, user.TenantID, user.ID).Scan(&userPts)
	estimate := estimateChatPoints(spec.DefaultRetail, in)
	supplyEstimate := estimateChatPoints(spec.DefaultSupply, in)
	if parseDecimal(tenantPts) < supplyEstimate || parseDecimal(userPts) < estimate {
		reply(w, 409, map[string]string{"error": "insufficient_points"})
		return
	}
	if spec.SecretRef == "demo" {
		text := "演示对话回复"
		usage := map[string]any{"prompt_tokens": float64(10), "completion_tokens": float64(5), "total_tokens": float64(15)}
		retail, supply := priceUsage(spec.PriceJSON, spec.DefaultRetail, spec.DefaultSupply, usage)
		if err := s.chargeChat(r, user.TenantID, user.ID, spec.ID, spec.ChannelID, in.Model, retail, supply, usage); err != nil {
			s.fail(w, r, err)
			return
		}
		s.consumeAPIKeyQuota(r, key, retail)
		convID := s.recordConversation(r, user.TenantID, user.ID, in, text, usage)
		if in.Stream {
			writeChatStream(w, in.Model, text)
			return
		}
		reply(w, 200, map[string]any{"id": randNo("chat"), "object": "chat.completion", "model": in.Model, "conversation_id": convID, "choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": text}, "finish_reason": "stop"}}, "usage": usage, "points_charged": retail})
		return
	}
	secret := os.Getenv(spec.SecretRef)
	if secret == "" {
		reply(w, 503, map[string]string{"error": "model_channel_not_configured"})
		return
	}
	upstreamBody, url, headers := buildUpstream(vendor, spec.Endpoint, secret, in)
	req, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, url, bytes.NewReader(upstreamBody))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("User-Agent", "agiadmin-saas/1.0")
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 120 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		reply(w, 502, map[string]string{"error": "upstream_unavailable"})
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		reply(w, 502, map[string]any{"error": "upstream_error", "status": resp.StatusCode})
		return
	}
	text, usage := parseUpstream(vendor, raw)
	retail, supply := priceUsage(spec.PriceJSON, spec.DefaultRetail, spec.DefaultSupply, usage)
	if err := s.chargeChat(r, user.TenantID, user.ID, spec.ID, spec.ChannelID, in.Model, retail, supply, usage); err != nil {
		s.fail(w, r, err)
		return
	}
	s.consumeAPIKeyQuota(r, key, retail)
	convID := s.recordConversation(r, user.TenantID, user.ID, in, text, usage)
	if in.Stream {
		writeChatStream(w, in.Model, text)
		return
	}
	reply(w, 200, map[string]any{"id": randNo("chat"), "object": "chat.completion", "model": in.Model, "conversation_id": convID,
		"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": text}, "finish_reason": "stop"}},
		"usage":   usage, "points_charged": retail})
}

// protocolAllows keeps each vendor on its own protocol entry point:
// Claude via /v1/messages, OpenAI via /v1/responses or /v1/chat/completions,
// Grok/DeepSeek (OpenAI-compatible) via /v1/chat/completions only.
func protocolAllows(path, vendor string) bool {
	switch {
	case strings.HasSuffix(path, "/messages"):
		return vendor == "claude"
	case strings.HasSuffix(path, "/responses"):
		return vendor == "openai"
	default:
		return vendor != "claude"
	}
}

func writeChatStream(w http.ResponseWriter, model, text string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	chunk, _ := json.Marshal(map[string]any{"id": randNo("chat"), "object": "chat.completion.chunk", "model": model, "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": text}, "finish_reason": "stop"}}})
	fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", chunk)
}

// recordConversation persists the exchange, creating a conversation when the
// caller did not supply one it owns.
func (s *server) recordConversation(r *http.Request, tenantID, userID int64, in chatInput, text string, usage map[string]any) int64 {
	convID := in.ConversationID
	if convID != 0 {
		var owned int64
		s.db.WithContext(r.Context()).Raw(`SELECT id FROM chat_conversation WHERE tenant_id=? AND user_id=? AND id=?`, tenantID, userID, convID).Scan(&owned)
		if owned == 0 {
			convID = 0
		}
	}
	if convID == 0 {
		title := fmt.Sprint(in.Messages[len(in.Messages)-1].Content)
		if len([]rune(title)) > 80 {
			title = string([]rune(title)[:80])
		}
		if err := s.db.WithContext(r.Context()).Exec(`INSERT INTO chat_conversation (tenant_id,user_id,title,model) VALUES (?,?,?,?)`, tenantID, userID, title, in.Model).Error; err != nil {
			return 0
		}
		s.db.WithContext(r.Context()).Raw(`SELECT LAST_INSERT_ID()`).Scan(&convID)
	}
	usageJSON, _ := json.Marshal(usage)
	_ = s.db.WithContext(r.Context()).Exec(`INSERT INTO chat_message (tenant_id,user_id,conversation_id,role,content,usage_json) VALUES (?,?,?,'user',?,NULL),(?,?,?,'assistant',?,?)`,
		tenantID, userID, convID, fmt.Sprint(in.Messages[len(in.Messages)-1].Content), tenantID, userID, convID, text, usageJSON).Error
	_ = s.db.WithContext(r.Context()).Exec(`UPDATE chat_conversation SET updated_at=UTC_TIMESTAMP(6) WHERE tenant_id=? AND user_id=? AND id=?`, tenantID, userID, convID).Error
	return convID
}

func vendorForPath(path, model string) string {
	if strings.HasSuffix(path, "/messages") {
		return "claude"
	}
	m := strings.ToLower(model)
	switch {
	case strings.HasPrefix(m, "claude"):
		return "claude"
	case strings.HasPrefix(m, "grok"):
		return "grok"
	case strings.HasPrefix(m, "deepseek"):
		return "deepseek"
	default:
		return "openai"
	}
}
func buildUpstream(vendor, endpoint, secret string, in chatInput) ([]byte, string, map[string]string) {
	endpoint = strings.TrimSuffix(endpoint, "/")
	if vendor == "claude" {
		max := in.MaxTokens
		if max <= 0 {
			max = 1024
		}
		payload := map[string]any{"model": in.Model, "max_tokens": max, "messages": in.Messages}
		if in.System != "" {
			payload["system"] = in.System
		}
		b, _ := json.Marshal(payload)
		return b, endpoint + "/v1/messages", map[string]string{"x-api-key": secret, "anthropic-version": "2023-06-01"}
	}
	payload := map[string]any{"model": in.Model, "messages": in.Messages, "stream": false}
	if in.MaxTokens > 0 {
		payload["max_tokens"] = in.MaxTokens
	}
	if in.Temperature != nil {
		payload["temperature"] = *in.Temperature
	}
	b, _ := json.Marshal(payload)
	return b, endpoint + "/v1/chat/completions", map[string]string{"Authorization": "Bearer " + secret}
}
func parseUpstream(vendor string, raw []byte) (string, map[string]any) {
	var v map[string]any
	_ = json.Unmarshal(raw, &v)
	usage := map[string]any{}
	if u, ok := v["usage"].(map[string]any); ok {
		usage = u
	}
	if vendor == "claude" {
		var sb strings.Builder
		if blocks, ok := v["content"].([]any); ok {
			for _, b := range blocks {
				if m, ok := b.(map[string]any); ok {
					sb.WriteString(fmt.Sprint(m["text"]))
				}
			}
		}
		return sb.String(), usage
	}
	if choices, ok := v["choices"].([]any); ok && len(choices) > 0 {
		if c, ok := choices[0].(map[string]any); ok {
			if msg, ok := c["message"].(map[string]any); ok {
				return fmt.Sprint(msg["content"]), usage
			}
		}
	}
	return "", usage
}
func estimateChatPoints(per1k string, in chatInput) float64 {
	chars := 0
	for _, m := range in.Messages {
		chars += len(fmt.Sprint(m.Content))
	}
	tokens := float64(chars/4 + in.MaxTokens + 256)
	return parseDecimal(per1k) * tokens / 1000
}
func usageNum(u map[string]any, keys ...string) float64 {
	for _, k := range keys {
		if v, ok := u[k].(float64); ok {
			return v
		}
	}
	return 0
}
func priceUsage(priceJSON, retailPer1k, supplyPer1k string, usage map[string]any) (float64, float64) {
	var prices map[string]float64
	_ = json.Unmarshal([]byte(priceJSON), &prices)
	input := usageNum(usage, "prompt_tokens", "input_tokens")
	output := usageNum(usage, "completion_tokens", "output_tokens")
	cache := usageNum(usage, "cache_read_input_tokens", "cached_tokens")
	thinking := usageNum(usage, "reasoning_tokens", "thinking_tokens")
	tool := usageNum(usage, "tool_tokens")
	if len(prices) > 0 {
		retail := (input*prices["input"] + output*prices["output"] + cache*prices["cache"] + thinking*prices["thinking"] + tool*prices["tool"]) / 1000
		supply := retail
		if parseDecimal(retailPer1k) > 0 {
			supply = retail * parseDecimal(supplyPer1k) / parseDecimal(retailPer1k)
		}
		return ceilPoints(retail), ceilPoints(supply)
	}
	total := input + output + cache + thinking + tool
	if total == 0 {
		total = 1
	}
	return ceilPoints(parseDecimal(retailPer1k) * total / 1000), ceilPoints(parseDecimal(supplyPer1k) * total / 1000)
}
func (s *server) chargeChat(r *http.Request, tenantID, userID, specID, channelID int64, model string, retail, supply float64, usage map[string]any) error {
	return s.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		var t, u struct{ Available, Frozen string }
		if err := tx.Table("tenant").Clauses(clause.Locking{Strength: "UPDATE"}).Select("available_points AS available,frozen_points AS frozen").Where("id=? AND status='active'", tenantID).Take(&t).Error; err != nil {
			return err
		}
		if err := tx.Table("user").Clauses(clause.Locking{Strength: "UPDATE"}).Select("available_points AS available,frozen_points AS frozen").Where("tenant_id=? AND id=? AND status='active'", tenantID, userID).Take(&u).Error; err != nil {
			return err
		}
		if parseDecimal(t.Available) < supply || parseDecimal(u.Available) < retail {
			return billing.ErrInsufficientBalance
		}
		consumeNo := randNo("chat")
		usageJSON, _ := json.Marshal(usage)
		if err := tx.Exec(`INSERT INTO ai_task (task_no,tenant_id,user_id,app_code,operation,status,progress,estimated_points,actual_points,finished_at) VALUES (?,?,?,'chat','chat','success',100,?,?,UTC_TIMESTAMP(6))`, randNo("task"), tenantID, userID, retail, retail).Error; err != nil {
			return err
		}
		var taskID int64
		tx.Raw(`SELECT LAST_INSERT_ID()`).Scan(&taskID)
		snap, _ := json.Marshal(map[string]any{"model": model, "retail": retail, "supply": supply})
		if err := tx.Exec(`INSERT INTO consumption_log (consume_no,tenant_id,user_id,task_id,call_key,channel_id,spec_id,upstream_request_no,price_snapshot,usage_snapshot,tenant_reserved,user_reserved,tenant_actual,user_actual,run_status,billing_status) VALUES (?,?,?,?, 'chat',?,?,?,?,?,?,?,?,?,'success','settled')`,
			consumeNo, tenantID, userID, taskID, channelID, specID, consumeNo, snap, usageJSON, supply, retail, supply, retail).Error; err != nil {
			return err
		}
		var consumptionID int64
		tx.Raw(`SELECT LAST_INSERT_ID()`).Scan(&consumptionID)
		debit := func(accountType string, accountID int64, avail, frozen string, amount float64) error {
			after := fmt.Sprintf("%.0f", parseDecimal(avail)-amount)
			return tx.Exec(`INSERT INTO point_log (tenant_id,account_type,account_id,source_type,source_no,entry_type,consumption_id,available_before,available_delta,available_after,frozen_before,frozen_delta,frozen_after,actor_type,reason) VALUES (?,?,?,?,?,'settle',?,?,?,?,?,0,?,'system','对话消费')`,
				tenantID, accountType, accountID, "consumption", consumeNo, consumptionID, avail, -amount, after, frozen, frozen).Error
		}
		if err := debit("tenant", tenantID, t.Available, t.Frozen, supply); err != nil {
			return err
		}
		if err := debit("user", userID, u.Available, u.Frozen, retail); err != nil {
			return err
		}
		if err := tx.Exec(`UPDATE tenant SET available_points=available_points-? WHERE id=?`, supply, tenantID).Error; err != nil {
			return err
		}
		return tx.Exec(`UPDATE user SET available_points=available_points-? WHERE tenant_id=? AND id=?`, retail, tenantID, userID).Error
	})
}

func ceilPoints(v float64) float64 {
	if v <= 0 {
		return 0
	}
	n := float64(int64(v))
	if n < v {
		n++
	}
	if n < 1 {
		n = 1
	}
	return n
}
