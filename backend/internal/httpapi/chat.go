package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"

	"agiadmin/backend/internal/app"
	"agiadmin/backend/internal/billing"
	"agiadmin/backend/internal/modelhub"
	"agiadmin/backend/internal/moderation"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	defaultChatMaxTokens = 1024
	maxChatMaxTokens     = 32768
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
	if in.MaxTokens < 0 || in.MaxTokens > maxChatMaxTokens {
		s.fail(w, r, billing.ErrInput)
		return
	}
	if in.MaxTokens == 0 {
		in.MaxTokens = defaultChatMaxTokens
	}
	// Content moderation before entitlement, pricing and any points
	// freeze: a hit rejects outright, nothing is generated or charged.
	review, err := moderation.New(s.db).Check(r.Context(), user.TenantID, user.ID, moderation.SceneChat, chatReviewText(in))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if review.Blocked {
		replyContentBlocked(w, review)
		return
	}
	// App entitlement: chat must be granted+enabled for the tenant and
	// included in the user's active membership plan.
	allowedApps, err := app.ForUser(r.Context(), s.db, user.TenantID, user.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !slices.Contains(allowedApps, "chat") {
		reply(w, 403, map[string]string{"error": "chat_access_required"})
		return
	}
	vendor := vendorForPath(r.URL.Path, in.Model)
	if !protocolAllows(r.URL.Path, vendor) {
		reply(w, 404, map[string]string{"error": "model_not_found_for_protocol"})
		return
	}
	pricing, route, err := modelhub.PricingFor(r.Context(), s.db, user.TenantID, in.Model, vendor)
	if err != nil {
		if errors.Is(err, modelhub.ErrModelNotPriced) {
			reply(w, 403, map[string]string{"error": "model_not_priced"})
			return
		}
		reply(w, 404, map[string]string{"error": "model_not_found_for_protocol"})
		return
	}
	chars := 0
	for _, message := range in.Messages {
		chars += len(fmt.Sprint(message.Content))
	}
	estimate, supplyEstimate := modelhub.EstimateChatPoints(pricing, chars, in.MaxTokens)
	reservation, err := s.reserveChat(r, user.TenantID, user.ID, key, in.Model, route, pricing,
		math.Ceil(estimate), math.Ceil(supplyEstimate))
	if err != nil {
		if errors.Is(err, billing.ErrInsufficientBalance) {
			reply(w, 409, map[string]string{"error": "insufficient_points"})
			return
		}
		s.fail(w, r, err)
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
		// Failure releases the whole reservation on both ledgers.
		if releaseErr := s.settleChat(r, reservation, key, in.Model, result, 0, 0, false); releaseErr != nil {
			s.log.Error("chat_release_failed", "error", releaseErr)
		}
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
	// Settle with the effective pricing resolved before the call
	// (price_rule overrides included), not the raw route defaults.
	retail, supply := modelhub.PriceChat(pricing, result.Usage)
	// Settlement is capped at the reservation (billing.FinalizeTx requires
	// actual <= reserved); the unused part returns to available.
	retail = math.Min(retail, reservation.Retail)
	supply = math.Min(supply, reservation.Supply)
	if err := s.settleChat(r, reservation, key, in.Model, result, retail, supply, true); err != nil {
		s.fail(w, r, err)
		return
	}
	convID := s.recordConversation(r, user.TenantID, user.ID, in, result.Text, result.UsageRaw)
	if in.Stream {
		writeChatStream(w, in.Model, result.Text)
		return
	}
	reply(w, 200, map[string]any{"id": randNo("chat"), "object": "chat.completion", "model": in.Model, "conversation_id": convID,
		"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": result.Text}, "finish_reason": "stop"}},
		"usage":   result.UsageRaw, "points_charged": retail})
}

// chatReviewText flattens the system prompt and every message's text
// (plain string or structured content parts) for moderation.
func chatReviewText(in chatInput) string {
	var b strings.Builder
	b.WriteString(in.System)
	var walk func(value any)
	walk = func(value any) {
		switch v := value.(type) {
		case string:
			b.WriteByte('\n')
			b.WriteString(v)
		case []any:
			for _, item := range v {
				walk(item)
			}
		case map[string]any:
			for _, item := range v {
				walk(item)
			}
		}
	}
	for _, message := range in.Messages {
		walk(message.Content)
	}
	return b.String()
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

// chatReservation is one pre-call freeze on both ledgers.
type chatReservation struct {
	ConsumptionID int64
	TaskID        int64
	ConsumeNo     string
	Retail        float64 // user points frozen
	Supply        float64 // tenant supply points frozen
}

// reserveChat freezes the estimated retail (user) and supply (tenant)
// points before the upstream call, in the same transaction as the task +
// consumption rows and the API-key quota deduction. Insufficient balance
// or quota on either side rejects the call before anything is frozen.
func (s *server) reserveChat(r *http.Request, tenantID, userID int64, key apiKeyAuth, model string, route modelhub.Route, pricing modelhub.ChatPrice, retail, supply float64) (chatReservation, error) {
	reservation := chatReservation{ConsumeNo: randNo("chat"), Retail: retail, Supply: supply}
	err := s.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		var t, u struct{ Available, Frozen string }
		if err := tx.Table("tenant").Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("available_points AS available,frozen_points AS frozen").
			Where("id=? AND status='active' AND (contract_expires_at IS NULL OR contract_expires_at>UTC_TIMESTAMP(6))", tenantID).
			Take(&t).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return billing.ErrInsufficientBalance
			}
			return err
		}
		if err := tx.Table("user").Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("available_points AS available,frozen_points AS frozen").
			Where("tenant_id=? AND id=? AND status='active'", tenantID, userID).Take(&u).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return billing.ErrInsufficientBalance
			}
			return err
		}
		if parseDecimal(t.Available) < supply || parseDecimal(u.Available) < retail {
			return billing.ErrInsufficientBalance
		}
		if key.ID > 0 && retail > 0 {
			// Atomic quota deduction: only succeeds while quota covers it.
			result := tx.Exec(`UPDATE api_key SET used_points=used_points+? WHERE id=? AND status='active' AND (quota_points IS NULL OR used_points+?<=quota_points)`, retail, key.ID, retail)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return billing.ErrInsufficientBalance
			}
		}
		if err := tx.Exec(`INSERT INTO ai_task (task_no,tenant_id,user_id,app_code,operation,status,progress,estimated_points) VALUES (?,?,?,'chat','chat','running',10,?)`,
			randNo("task"), tenantID, userID, retail).Error; err != nil {
			return err
		}
		tx.Raw(`SELECT LAST_INSERT_ID()`).Scan(&reservation.TaskID)
		snap, _ := json.Marshal(map[string]any{"model": model, "upstream_model": route.UpstreamModel,
			"billing_mode": pricing.BillingMode, "retail": retail, "supply": supply})
		var apiKey any
		if key.ID > 0 {
			apiKey = key.ID
		}
		if err := tx.Exec(`INSERT INTO consumption_log
		 (consume_no,tenant_id,user_id,task_id,call_key,channel_id,spec_id,api_key_id,app_code,public_model,upstream_model,
		  billing_mode,request_id,quantity,upstream_request_no,price_snapshot,
		  tenant_reserved,user_reserved,run_status,billing_status)
		 VALUES (?,?,?,?, 'chat',?,?,?,'chat',?,?,?,?,1,?,?,?,?,'running','reserved')`,
			reservation.ConsumeNo, tenantID, userID, reservation.TaskID, route.ChannelID, route.SpecID, apiKey,
			model, route.UpstreamModel, pricing.BillingMode, r.Header.Get("X-Request-ID"),
			reservation.ConsumeNo, snap, supply, retail).Error; err != nil {
			return err
		}
		tx.Raw(`SELECT LAST_INSERT_ID()`).Scan(&reservation.ConsumptionID)
		reserve := func(accountType string, accountID int64, avail, frozen string, amount float64) error {
			return tx.Exec(`INSERT INTO point_log (tenant_id,account_type,account_id,source_type,source_no,entry_type,consumption_id,available_before,available_delta,available_after,frozen_before,frozen_delta,frozen_after,actor_type,reason) VALUES (?,?,?,?,?,'reserve',?,?,?,?,?,?,?, 'system','对话预占')`,
				tenantID, accountType, accountID, "consumption", reservation.ConsumeNo, reservation.ConsumptionID,
				avail, -amount, parseDecimal(avail)-amount, frozen, amount, parseDecimal(frozen)+amount).Error
		}
		if err := reserve("tenant", tenantID, t.Available, t.Frozen, supply); err != nil {
			return err
		}
		if err := reserve("user", userID, u.Available, u.Frozen, retail); err != nil {
			return err
		}
		if err := tx.Exec(`UPDATE tenant SET available_points=available_points-?,frozen_points=frozen_points+? WHERE id=?`, supply, supply, tenantID).Error; err != nil {
			return err
		}
		return tx.Exec(`UPDATE user SET available_points=available_points-?,frozen_points=frozen_points+? WHERE tenant_id=? AND id=?`, retail, retail, tenantID, userID).Error
	})
	return reservation, err
}

// settleChat finalizes a reservation through the shared billing mechanism:
// success settles actual points (unused reservation returns to available),
// failure releases everything. The call-detail row is updated with the
// route that actually served (or last tried) and the API-key quota is
// adjusted from the reserved estimate to the settled amount.
func (s *server) settleChat(r *http.Request, reservation chatReservation, key apiKeyAuth, model string, result modelhub.ChatResult, retail, supply float64, success bool) error {
	return s.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		if result.Route.SpecID != 0 {
			attemptsJSON, _ := json.Marshal(result.Attempts)
			snap, _ := json.Marshal(map[string]any{"model": model, "upstream_model": result.Route.UpstreamModel,
				"billing_mode": result.Pricing.BillingMode, "retail": retail, "supply": supply})
			if err := tx.Exec(`UPDATE consumption_log SET channel_id=?,spec_id=?,upstream_model=?,billing_mode=?,
			 route_attempts=?,input_tokens=?,output_tokens=?,cache_tokens=?,thinking_tokens=?,tool_tokens=?,
			 duration_ms=?,price_snapshot=? WHERE id=?`,
				result.Route.ChannelID, result.Route.SpecID, result.Route.UpstreamModel, result.Pricing.BillingMode,
				attemptsJSON, int64(result.Usage.Input), int64(result.Usage.Output), int64(result.Usage.Cache),
				int64(result.Usage.Thinking), int64(result.Usage.Tool), result.DurationMS, snap,
				reservation.ConsumptionID).Error; err != nil {
				return err
			}
		}
		usageJSON, _ := json.Marshal(result.UsageRaw)
		if err := billing.FinalizeTx(r.Context(), tx, reservation.ConsumptionID, billing.FinalizeInput{
			Success:      success,
			TenantActual: fmt.Sprintf("%.0f", supply),
			UserActual:   fmt.Sprintf("%.0f", retail),
			Usage:        usageJSON,
			Quantity:     1,
			Reason:       "对话消费",
		}); err != nil {
			return err
		}
		if key.ID > 0 {
			// Quota was charged the estimate at reserve time; refund the
			// difference (the whole estimate on failure).
			refund := reservation.Retail
			if success {
				refund = reservation.Retail - retail
			}
			if refund > 0 {
				return tx.Exec(`UPDATE api_key SET used_points=GREATEST(used_points-?,0) WHERE id=?`, refund, key.ID).Error
			}
		}
		return nil
	})
}
