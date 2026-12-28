package modelhub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"gorm.io/gorm"
)

var (
	ErrSecretMissing   = errors.New("channel secret is not configured")
	ErrUpstream        = errors.New("upstream request failed")
	ErrUpstreamUnreach = errors.New("upstream unreachable")
)

// UpstreamError carries the upstream HTTP status without leaking the key.
type UpstreamError struct {
	Status int
}

func (e *UpstreamError) Error() string {
	return fmt.Sprintf("%s: status %d", ErrUpstream, e.Status)
}
func (e *UpstreamError) Unwrap() error { return ErrUpstream }

// UpstreamModel is one entry of the upstream model catalog.
type UpstreamModel struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name,omitempty"`
	OwnedBy     string `json:"owned_by,omitempty"`
	// AppCode is the inferred application ("chat" or "image") used to
	// pre-fill the import dialog; Supported is false for video models,
	// which this system cannot import yet.
	AppCode   string `json:"app_code"`
	Supported bool   `json:"supported"`
}

// FetchOptions optionally overrides the saved channel for a pre-save check.
type FetchOptions struct {
	Endpoint     string `json:"endpoint"`
	ProviderType string `json:"provider_type"`
	Secret       string `json:"secret"`
	SecretRef    string `json:"secret_ref"`
}

// modelsURL joins GET /v1/models onto a channel endpoint that may or may not
// already end in /v1.
func modelsURL(endpoint string) string {
	endpoint = strings.TrimSuffix(strings.TrimSpace(endpoint), "/")
	if strings.HasSuffix(endpoint, "/v1") {
		return endpoint + "/models"
	}
	return endpoint + "/v1/models"
}

// upstreamRequest builds the authenticated catalog request. Claude uses
// x-api-key + anthropic-version; OpenAI/Grok/DeepSeek and relays use Bearer.
func upstreamRequest(ctx context.Context, providerType, endpoint, secret string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, modelsURL(endpoint), nil)
	if err != nil {
		return nil, ErrInput
	}
	req.Header.Set("User-Agent", "agiadmin-saas/1.0")
	req.Header.Set("Accept", "application/json")
	if strings.EqualFold(providerType, "claude") {
		req.Header.Set("x-api-key", secret)
		req.Header.Set("anthropic-version", "2023-06-01")
	} else {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	return req, nil
}

func parseUpstreamModels(data []byte) ([]UpstreamModel, error) {
	var envelope struct {
		Data   []json.RawMessage `json:"data"`
		Models []json.RawMessage `json:"models"`
	}
	if json.Unmarshal(data, &envelope) == nil && (envelope.Data != nil || envelope.Models != nil) {
		raw := envelope.Data
		if raw == nil {
			raw = envelope.Models
		}
		return cleanModels(decodeUpstreamModels(raw)), nil
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, ErrUpstream
	}
	return cleanModels(decodeUpstreamModels(raw)), nil
}

// decodeUpstreamModels accepts object entries (with optional type /
// capability metadata) and bare id strings, and labels each model with
// its inferred application type.
func decodeUpstreamModels(raw []json.RawMessage) []UpstreamModel {
	models := make([]UpstreamModel, 0, len(raw))
	for _, item := range raw {
		var id string
		if json.Unmarshal(item, &id) == nil {
			appCode, supported := classifyModel(id, nil)
			models = append(models, UpstreamModel{ID: id, AppCode: appCode, Supported: supported})
			continue
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(item, &fields) != nil {
			continue
		}
		model := UpstreamModel{
			ID:          rawString(fields, "id", "name", "model"),
			DisplayName: rawString(fields, "display_name", "displayName"),
			OwnedBy:     rawString(fields, "owned_by", "ownedBy"),
		}
		model.AppCode, model.Supported = classifyModel(model.ID, metadataHints(fields))
		models = append(models, model)
	}
	return models
}

func rawString(fields map[string]json.RawMessage, keys ...string) string {
	for _, key := range keys {
		if value, ok := fields[key]; ok {
			var s string
			if json.Unmarshal(value, &s) == nil && strings.TrimSpace(s) != "" {
				return s
			}
		}
	}
	return ""
}

func cleanModels(models []UpstreamModel) []UpstreamModel {
	result := make([]UpstreamModel, 0, len(models))
	seen := map[string]bool{}
	for _, model := range models {
		model.ID = strings.TrimSpace(model.ID)
		if model.ID == "" || seen[model.ID] {
			continue
		}
		seen[model.ID] = true
		result = append(result, model)
	}
	return result
}

var upstreamClient = &http.Client{Timeout: 15 * time.Second}

// FetchModels pulls the model catalog from the channel's upstream account.
func FetchModels(ctx context.Context, db *gorm.DB, channelID int64, options FetchOptions) ([]UpstreamModel, error) {
	channel, err := loadChannelSecret(ctx, db, channelID)
	if err != nil {
		return nil, err
	}
	providerType := strings.ToLower(strings.TrimSpace(options.ProviderType))
	if providerType == "" {
		providerType = channel.ProviderType
	}
	if !ValidProviderType(providerType) {
		return nil, ErrInput
	}
	endpoint := strings.TrimSpace(options.Endpoint)
	if endpoint == "" {
		endpoint = channel.Endpoint
	}
	// Changing the endpoint requires a freshly supplied secret: the stored
	// key must never be sent to a new address the caller typed in.
	endpointChanged := strings.TrimSuffix(endpoint, "/") != strings.TrimSuffix(strings.TrimSpace(channel.Endpoint), "/")
	if endpointChanged && strings.TrimSpace(options.Secret) == "" && strings.TrimSpace(options.SecretRef) == "" {
		return nil, ErrSecretMissing
	}
	secret := strings.TrimSpace(options.Secret)
	if secret == "" {
		secret = strings.TrimSpace(options.SecretRef)
	}
	if secret == "" {
		secret = ResolveSecret(channel.SecretRef)
	} else {
		secret = ResolveSecret(secret)
	}
	if endpoint == "" {
		return nil, ErrInput
	}
	if secret == "" || secret == "demo" {
		return nil, ErrSecretMissing
	}
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := upstreamRequest(reqCtx, providerType, endpoint, secret)
	if err != nil {
		return nil, err
	}
	resp, err := upstreamClient.Do(req)
	if err != nil {
		return nil, ErrUpstreamUnreach
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, ErrUpstreamUnreach
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &UpstreamError{Status: resp.StatusCode}
	}
	return parseUpstreamModels(data)
}

// TestResult is the channel connectivity check outcome.
type TestResult struct {
	OK         bool   `json:"ok"`
	ModelCount int    `json:"model_count"`
	LatencyMS  int64  `json:"latency_ms"`
	Error      string `json:"error,omitempty"`
	Status     int    `json:"status,omitempty"`
}

// TestChannel checks upstream connectivity via the model catalog endpoint.
func TestChannel(ctx context.Context, db *gorm.DB, channelID int64, options FetchOptions) (TestResult, error) {
	start := time.Now()
	models, err := FetchModels(ctx, db, channelID, options)
	result := TestResult{LatencyMS: time.Since(start).Milliseconds()}
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return result, err
		}
		result.Error = err.Error()
		var upstreamErr *UpstreamError
		if errors.As(err, &upstreamErr) {
			result.Status = upstreamErr.Status
			result.Error = "upstream_error"
		} else if errors.Is(err, ErrSecretMissing) {
			result.Error = "channel_secret_missing"
		} else if errors.Is(err, ErrUpstreamUnreach) {
			result.Error = "upstream_unreachable"
		}
		return result, nil
	}
	result.OK = true
	result.ModelCount = len(models)
	return result, nil
}

// ModelTestResult is one model's live test outcome on one channel.
type ModelTestResult struct {
	OK        bool   `json:"ok"`
	SpecID    int64  `json:"spec_id,string"`
	Model     string `json:"model"`
	AppCode   string `json:"app_code"`
	LatencyMS int64  `json:"latency_ms"`
	Status    int    `json:"status,omitempty"`
	Error     string `json:"error,omitempty"`
	Message   string `json:"message,omitempty"`
}

// TestModel sends one minimal live request for a single imported model on
// its own channel (no scheduler failover, no points charged): chat models
// get a one-word ping, image models generate one test image.
func TestModel(ctx context.Context, db *gorm.DB, channelID, specID int64) (ModelTestResult, error) {
	start := time.Now()
	var spec struct {
		ID            int64
		AppCode       string
		PublicModel   string
		UpstreamModel string
	}
	err := db.WithContext(ctx).Table("channel_spec").
		Select("id,app_code,public_model,upstream_model").
		Where("id=? AND channel_id=?", specID, channelID).Take(&spec).Error
	if err != nil {
		return ModelTestResult{}, err
	}
	result := ModelTestResult{SpecID: spec.ID, Model: spec.PublicModel, AppCode: spec.AppCode}
	finish := func(ok bool, status int, errCode, message string) ModelTestResult {
		result.OK, result.Status, result.Error, result.Message = ok, status, errCode, message
		result.LatencyMS = time.Since(start).Milliseconds()
		if ok {
			_ = ReportRouteSuccess(ctx, db, spec.ID)
		} else {
			_ = ReportRouteFailure(ctx, db, spec.ID)
		}
		return result
	}
	channel, err := loadChannelSecret(ctx, db, channelID)
	if err != nil {
		return result, err
	}
	secret := ResolveSecret(channel.SecretRef)
	if secret == "demo" {
		return finish(true, 200, "", "演示渠道"), nil
	}
	if secret == "" {
		return finish(false, 0, "channel_secret_missing", "未配置 API Key"), nil
	}
	if spec.AppCode == "image" {
		status, err := callUpstreamImageTest(ctx, channel, spec.UpstreamModel, secret)
		if err != nil {
			return finish(false, status, testErrCode(err), err.Error()), nil
		}
		return finish(true, status, "", "生图正常"), nil
	}
	reqCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	_, _, status, _, err := callUpstreamChat(reqCtx,
		ChatRequest{Vendor: channel.ProviderType, MaxTokens: 16,
			Messages: []ChatMessage{{Role: "user", Content: "ping"}}},
		Route{Endpoint: channel.Endpoint, UpstreamModel: spec.UpstreamModel}, secret)
	if err != nil {
		return finish(false, status, testErrCode(err), err.Error()), nil
	}
	return finish(true, status, "", "对话正常"), nil
}

func testErrCode(err error) string {
	var upstreamErr *UpstreamError
	if errors.As(err, &upstreamErr) {
		return "upstream_error"
	}
	if errors.Is(err, ErrSecretMissing) {
		return "channel_secret_missing"
	}
	return "upstream_unreachable"
}

func callUpstreamImageTest(ctx context.Context, channel channelSecret, model, secret string) (int, error) {
	endpoint := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(channel.Endpoint), "/"), "/v1")
	body, _ := json.Marshal(map[string]any{"model": model, "prompt": "a simple test image", "n": 1, "size": "1024x1024"})
	reqCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint+"/v1/images/generations", bytes.NewReader(body))
	if err != nil {
		return 0, ErrInput
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("User-Agent", "agiadmin-saas/1.0")
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 120 * time.Second}).Do(req)
	if err != nil {
		return 0, ErrUpstreamUnreach
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, &UpstreamError{Status: resp.StatusCode}
	}
	return resp.StatusCode, nil
}

// ImportModels batch-creates model routes under one channel. The same public
// model on other channels is fine (scheduler failover); re-importing the
// same model on this channel updates its route and pricing.
func ImportModels(ctx context.Context, db *gorm.DB, channelID int64, inputs []SpecInput) ([]Spec, error) {
	if channelID <= 0 || len(inputs) == 0 || len(inputs) > 500 {
		return nil, ErrInput
	}
	seen := map[string]bool{}
	for i := range inputs {
		if err := inputs[i].normalize(); err != nil {
			return nil, err
		}
		key := inputs[i].AppCode + ":" + inputs[i].PublicModel
		if seen[key] {
			return nil, ErrInput
		}
		seen[key] = true
	}
	ids := make([]int64, 0, len(inputs))
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var channelIDCheck int64
		if err := tx.Table("channel").Select("id").Where("id=?", channelID).Take(&channelIDCheck).Error; err != nil {
			return err
		}
		for _, in := range inputs {
			id, err := upsertSpec(tx, channelID, 0, in)
			if err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	result := make([]Spec, 0, len(ids))
	for _, id := range ids {
		spec, err := getSpec(ctx, db, channelID, id)
		if err != nil {
			return nil, err
		}
		result = append(result, spec)
	}
	return result, nil
}
