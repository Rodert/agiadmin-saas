package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"agiadmin/backend/internal/billing"
	"agiadmin/backend/internal/modelhub"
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
// Routing, failover and pricing live in the model hub; this handler owns
// auth, balance checks, charging the ledger once, and the call detail row.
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
	pricing, _, err := modelhub.PricingFor(r.Context(), s.db, in.Model, vendor)
	if err != nil {
		reply(w, 404, map[string]string{"error": "model_not_found_for_protocol"})
		return
	}
	// Supply coverage + user balance precheck; failure deducts nothing.
	var tenantPts, userPts string
	s.db.WithContext(r.Context()).Raw(`SELECT available_points FROM tenant WHERE id=?`, user.TenantID).Scan(&tenantPts)
	s.db.WithContext(r.Context()).Raw(`SELECT available_points FROM user WHERE tenant_id=? AND id=?`, user.TenantID, user.ID).Scan(&userPts)
	chars := 0
	for _, message := range in.Messages {
		chars += len(fmt.Sprint(message.Content))
	}
	estimate, supplyEstimate := modelhub.EstimateChatPoints(pricing, chars, in.MaxTokens)
	if parseDecimal(tenantPts) < supplyEstimate || parseDecimal(userPts) < estimate {
		reply(w, 409, map[string]string{"error": "insufficient_points"})
		return
	}
	messages := make([]modelhub.ChatMessage, 0, len(in.Messages))
	for _, message := range in.Messages {
		messages = append(messages, modelhub.ChatMessage{Role: message.Role, Content: message.Content})
	}
	result, err := modelhub.ExecuteChat(r.Context(), s.db, modelhub.ChatRequest{
		PublicModel: in.Model, Vendor: vendor, Messages: messages,
		System: in.System, MaxTokens: in.MaxTokens, Temperature: in.Temperature,
	})
	if err != nil {
		s.recordFailedChat(r, user.TenantID, user.ID, key.ID, in.Model, result)
		switch {
		case errors.Is(err, modelhub.ErrModelNotFound):
			reply(w, 404, map[string]string{"error": "model_not_found_for_protocol"})
		case errors.Is(err, modelhub.ErrChannelNotConfigured):
			reply(w, 503, map[string]string{"error": "model_channel_not_configured"})
		default:
			var upstreamErr *modelhub.UpstreamError
			if errors.As(err, &upstreamErr) {
				reply(w, 502, map[string]any{"error": "upstream_error", "status": upstreamErr.Status})
			} else {
				reply(w, 502, map[string]string{"error": "upstream_unavailable"})
			}
		}
		return
	}
	retail, supply := modelhub.PriceChat(result.Pricing, result.Usage)
	if err := s.chargeChat(r, user.TenantID, user.ID, key.ID, in.Model, result, retail, supply); err != nil {
		s.fail(w, r, err)
		return
	}
	s.consumeAPIKeyQuota(r, key, retail)
	convID := s.recordConversation(r, user.TenantID, user.ID, in, result.Text, result.UsageRaw)
	if in.Stream {
		writeChatStream(w, in.Model, result.Text)
		return
	}
	reply(w, 200, map[string]any{"id": randNo("chat"), "object": "chat.completion", "model": in.Model, "conversation_id": convID,
		"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": result.Text}, "finish_reason": "stop"}},
		"usage":   result.UsageRaw, "points_charged": retail})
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

// chargeChat settles one successful chat call and writes its call detail
// row (actual channel, billing mode, usage, duration, request id).
func (s *server) chargeChat(r *http.Request, tenantID, userID, apiKeyID int64, model string, result modelhub.ChatResult, retail, supply float64) error {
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
		taskID, consumptionID, err := insertChatCall(tx, r, tenantID, userID, apiKeyID, model, result, consumeNo, supply, retail, "success", "settled")
		if err != nil {
			return err
		}
		_ = taskID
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

// recordFailedChat writes a zero-point call detail row for a failed upstream
// call so every call is visible in the admin call log.
func (s *server) recordFailedChat(r *http.Request, tenantID, userID, apiKeyID int64, model string, result modelhub.ChatResult) {
	if result.Route.SpecID == 0 {
		return
	}
	err := s.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		_, _, err := insertChatCall(tx, r, tenantID, userID, apiKeyID, model, result, randNo("chat"), 0, 0, "failed", "released")
		return err
	})
	if err != nil {
		s.log.Error("chat_call_log_failed", "error", err)
	}
}

func insertChatCall(tx *gorm.DB, r *http.Request, tenantID, userID, apiKeyID int64, model string, result modelhub.ChatResult, consumeNo string, supply, retail float64, runStatus, billingStatus string) (int64, int64, error) {
	usageJSON, _ := json.Marshal(result.UsageRaw)
	attemptsJSON, _ := json.Marshal(result.Attempts)
	taskStatus := runStatus
	if err := tx.Exec(`INSERT INTO ai_task (task_no,tenant_id,user_id,app_code,operation,status,progress,estimated_points,actual_points,finished_at) VALUES (?,?,?,'chat','chat',?,100,?,?,UTC_TIMESTAMP(6))`,
		randNo("task"), tenantID, userID, taskStatus, retail, retail).Error; err != nil {
		return 0, 0, err
	}
	var taskID int64
	tx.Raw(`SELECT LAST_INSERT_ID()`).Scan(&taskID)
	snap, _ := json.Marshal(map[string]any{"model": model, "upstream_model": result.Route.UpstreamModel,
		"billing_mode": result.Pricing.BillingMode, "retail": retail, "supply": supply})
	var apiKey any
	if apiKeyID > 0 {
		apiKey = apiKeyID
	}
	if err := tx.Exec(`INSERT INTO consumption_log
	 (consume_no,tenant_id,user_id,task_id,call_key,channel_id,spec_id,api_key_id,app_code,public_model,upstream_model,
	  billing_mode,request_id,route_attempts,input_tokens,output_tokens,cache_tokens,thinking_tokens,tool_tokens,
	  quantity,duration_ms,finished_at,upstream_request_no,price_snapshot,usage_snapshot,
	  tenant_reserved,user_reserved,tenant_actual,user_actual,run_status,billing_status)
	 VALUES (?,?,?,?, 'chat',?,?,?,'chat',?,?,?,?,?,?,?,?,?,?,1,?,UTC_TIMESTAMP(6),?,?,?,?,?,?,?,?,?)`,
		consumeNo, tenantID, userID, taskID, result.Route.ChannelID, result.Route.SpecID, apiKey,
		model, result.Route.UpstreamModel, result.Pricing.BillingMode, r.Header.Get("X-Request-ID"), attemptsJSON,
		int64(result.Usage.Input), int64(result.Usage.Output), int64(result.Usage.Cache),
		int64(result.Usage.Thinking), int64(result.Usage.Tool), result.DurationMS,
		consumeNo, snap, usageJSON, supply, retail, supply, retail, runStatus, billingStatus).Error; err != nil {
		return 0, 0, err
	}
	var consumptionID int64
	tx.Raw(`SELECT LAST_INSERT_ID()`).Scan(&consumptionID)
	return taskID, consumptionID, nil
}
