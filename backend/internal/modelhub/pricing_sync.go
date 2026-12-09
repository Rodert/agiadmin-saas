package modelhub

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

// ErrPricingUnavailable means the upstream exposes no New API style
// /api/pricing endpoint (official direct channels do not), so there is
// nothing to sync.
var ErrPricingUnavailable = errors.New("upstream pricing endpoint unavailable")

// UpstreamPrice is one model entry of a New API style /api/pricing reply.
// Ratio 1 = $0.002/1K tokens = $2/1M = 200 points/1M input tokens.
// ModelPrice is a flat USD price per request/image.
type UpstreamPrice struct {
	ModelName       string   `json:"model_name"`
	QuotaType       int      `json:"quota_type"`
	ModelRatio      *float64 `json:"model_ratio,omitempty"`
	CompletionRatio *float64 `json:"completion_ratio,omitempty"`
	CacheRatio      *float64 `json:"cache_ratio,omitempty"`
	ModelPrice      *float64 `json:"model_price,omitempty"`
}

func (p UpstreamPrice) flat() bool {
	if p.QuotaType == 1 {
		return p.ModelPrice != nil
	}
	return p.ModelPrice != nil && *p.ModelPrice > 0 &&
		(p.ModelRatio == nil || *p.ModelRatio <= 0)
}

// PriceSyncRow compares one imported spec's current supply price with the
// upstream price converted to points. Usage prices are points per 1M
// tokens for display; flat prices are points per request/image.
type PriceSyncRow struct {
	SpecID         int64              `json:"spec_id,string"`
	PublicModel    string             `json:"public_model"`
	UpstreamModel  string             `json:"upstream_model"`
	AppCode        string             `json:"app_code"`
	BillingMode    string             `json:"billing_mode"`
	Selectable     bool               `json:"selectable"`
	Reason         string             `json:"reason,omitempty"`
	Changed        bool               `json:"changed"`
	CurrentSupply  map[string]float64 `json:"current_supply"`
	UpstreamSupply map[string]float64 `json:"upstream_supply"`
	ModelRatio     *float64           `json:"model_ratio,omitempty"`
	ModelPriceUSD  *float64           `json:"model_price_usd,omitempty"`

	// apply payload, not exposed
	modelPriceID     int64
	newDefaultSupply string
	newSupplyJSON    string
}

// PriceSyncPreview is the sync dialog data: matched specs plus how many
// upstream models have no imported spec on this channel.
type PriceSyncPreview struct {
	Items             []PriceSyncRow `json:"items"`
	UpstreamCount     int            `json:"upstream_count"`
	UnmatchedUpstream int            `json:"unmatched_upstream"`
}

func pricingURL(endpoint string) string {
	endpoint = strings.TrimSuffix(strings.TrimSpace(endpoint), "/")
	endpoint = strings.TrimSuffix(endpoint, "/v1")
	return endpoint + "/api/pricing"
}

func parseUpstreamPricing(data []byte) ([]UpstreamPrice, error) {
	var envelope struct {
		Success *bool           `json:"success"`
		Data    json.RawMessage `json:"data"`
	}
	raw := data
	if json.Unmarshal(data, &envelope) == nil && len(envelope.Data) > 0 {
		if envelope.Success != nil && !*envelope.Success {
			return nil, ErrPricingUnavailable
		}
		raw = envelope.Data
	}
	var entries []struct {
		UpstreamPrice
		Model string `json:"model"`
		ID    string `json:"id"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, ErrPricingUnavailable
	}
	result := make([]UpstreamPrice, 0, len(entries))
	seen := map[string]bool{}
	for _, entry := range entries {
		price := entry.UpstreamPrice
		if price.ModelName == "" {
			price.ModelName = entry.Model
		}
		if price.ModelName == "" {
			price.ModelName = entry.ID
		}
		price.ModelName = strings.TrimSpace(price.ModelName)
		if price.ModelName == "" || seen[price.ModelName] {
			continue
		}
		if !price.flat() && (price.ModelRatio == nil || *price.ModelRatio <= 0) {
			continue
		}
		seen[price.ModelName] = true
		result = append(result, price)
	}
	if len(result) == 0 {
		return nil, ErrPricingUnavailable
	}
	return result, nil
}

// fetchUpstreamPricing pulls /api/pricing from the channel's own endpoint.
// The stored key is only ever sent to that saved endpoint.
func fetchUpstreamPricing(ctx context.Context, channel channelSecret) ([]UpstreamPrice, error) {
	if channel.ProviderType == "demo" {
		return nil, ErrPricingUnavailable
	}
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, pricingURL(channel.Endpoint), nil)
	if err != nil {
		return nil, ErrInput
	}
	req.Header.Set("User-Agent", "agiadmin-saas/1.0")
	req.Header.Set("Accept", "application/json")
	if secret := ResolveSecret(channel.SecretRef); secret != "" && secret != "demo" {
		req.Header.Set("Authorization", "Bearer "+secret)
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
		return nil, ErrPricingUnavailable
	}
	return parseUpstreamPricing(data)
}

func roundPoints(value float64) float64 {
	return math.Round(value*10000) / 10000
}

// buildPriceSyncRows matches upstream prices to this channel's specs by
// upstream model name (public name as fallback) and converts to points.
// Only supply prices sync; retail is untouched, so a billing-mode mismatch
// is reported instead of silently changing the mode's meaning for retail.
// syncSpec is one channel relation joined with its model's price.
type syncSpec struct {
	Spec
	ModelPriceID    int64
	BillingMode     string
	DefaultSupply   string
	SupplyPriceJSON string
}

func buildPriceSyncRows(specs []syncSpec, prices []UpstreamPrice) PriceSyncPreview {
	byModel := map[string]UpstreamPrice{}
	for _, price := range prices {
		byModel[price.ModelName] = price
	}
	preview := PriceSyncPreview{Items: []PriceSyncRow{}, UpstreamCount: len(prices)}
	matched := map[string]bool{}
	seenModel := map[string]bool{}
	for _, spec := range specs {
		// One price per model: sync each model once even if this channel
		// somehow lists it under several relations.
		if seenModel[spec.AppCode+":"+spec.PublicModel] {
			continue
		}
		seenModel[spec.AppCode+":"+spec.PublicModel] = true
		price, ok := byModel[spec.UpstreamModel]
		if !ok {
			price, ok = byModel[spec.PublicModel]
		}
		if !ok {
			continue
		}
		matched[price.ModelName] = true
		row := PriceSyncRow{
			SpecID: spec.ID, PublicModel: spec.PublicModel, UpstreamModel: spec.UpstreamModel,
			AppCode: spec.AppCode, BillingMode: spec.BillingMode,
			ModelRatio: price.ModelRatio, ModelPriceUSD: price.ModelPrice,
			modelPriceID: spec.ModelPriceID,
		}
		current := ParseChatPrice(spec.BillingMode, spec.DefaultSupply, "0", "{}", spec.SupplyPriceJSON)
		switch {
		case spec.BillingMode == BillingUsage && !price.flat():
			input := *price.ModelRatio * 200 // points per 1M tokens
			upstream := map[string]float64{"input": roundPoints(input)}
			if price.CompletionRatio != nil {
				upstream["output"] = roundPoints(input * *price.CompletionRatio)
			}
			if price.CacheRatio != nil {
				upstream["cache"] = roundPoints(input * *price.CacheRatio)
			}
			row.CurrentSupply = map[string]float64{}
			for _, key := range []string{"input", "output", "cache"} {
				if value, ok := current.SupplyPrices[key]; ok {
					row.CurrentSupply[key] = roundPoints(value * 1000)
				}
			}
			if len(row.CurrentSupply) == 0 {
				row.CurrentSupply["input"] = roundPoints(pointsValue(spec.DefaultSupply) * 1000)
			}
			row.UpstreamSupply = upstream
			row.Selectable = true
			// Per-1k supply prices; thinking/tool and any component the
			// upstream does not price keep their current values.
			merged := map[string]float64{}
			for key, value := range current.SupplyPrices {
				merged[key] = value
			}
			for key, value := range upstream {
				merged[key] = roundPoints(value / 1000)
			}
			encoded, _ := json.Marshal(merged)
			row.newSupplyJSON = string(encoded)
		case spec.BillingMode != BillingUsage && price.flat():
			flat := math.Round(*price.ModelPrice * 100) // USD -> points, integer column
			row.CurrentSupply = map[string]float64{"flat": pointsValue(spec.DefaultSupply)}
			row.UpstreamSupply = map[string]float64{"flat": flat}
			row.Selectable = true
			row.newDefaultSupply = strconv.FormatInt(int64(flat), 10)
		default:
			row.Selectable = false
			if price.flat() {
				row.Reason = "上游按次定价，本站该模型是按 token 计费，先改计费模式再同步"
				row.UpstreamSupply = map[string]float64{"flat": math.Round(*price.ModelPrice * 100)}
			} else {
				row.Reason = "上游按 token 定价，本站该模型是按次/按张计费，先改计费模式再同步"
				row.UpstreamSupply = map[string]float64{"input": roundPoints(*price.ModelRatio * 200)}
			}
			row.CurrentSupply = map[string]float64{"flat": pointsValue(spec.DefaultSupply)}
			if spec.BillingMode == BillingUsage {
				row.CurrentSupply = map[string]float64{"input": roundPoints(pointsValue(spec.DefaultSupply) * 1000)}
			}
		}
		for key, value := range row.UpstreamSupply {
			if row.CurrentSupply[key] != value {
				row.Changed = true
			}
		}
		preview.Items = append(preview.Items, row)
	}
	preview.UnmatchedUpstream = len(prices) - len(matched)
	sort.Slice(preview.Items, func(i, j int) bool {
		return preview.Items[i].PublicModel < preview.Items[j].PublicModel
	})
	return preview
}

func priceSyncPreview(ctx context.Context, db *gorm.DB, channelID int64) (PriceSyncPreview, error) {
	channel, err := loadChannelSecret(ctx, db, channelID)
	if err != nil {
		return PriceSyncPreview{}, err
	}
	prices, err := fetchUpstreamPricing(ctx, channel)
	if err != nil {
		return PriceSyncPreview{}, err
	}
	specs := []syncSpec{}
	err = db.WithContext(ctx).Raw(`SELECT s.id,s.channel_id,s.app_code,s.spec_code,
	 s.public_model AS model,s.public_model,s.upstream_model,s.priority,s.weight,
	 s.health_status,s.consecutive_failures,s.cooldown_until,s.status,
	 COALESCE(p.id,0) AS model_price_id,
	 COALESCE(p.billing_mode,IF(s.app_code='image','per_image','usage')) AS billing_mode,
	 COALESCE(p.default_supply,0) AS default_supply,
	 COALESCE(p.supply_price_json,'{}') AS supply_price_json
	 FROM channel_spec s
	 LEFT JOIN model_price p ON p.app_code=s.app_code AND p.public_model=s.public_model
	 WHERE s.channel_id=? ORDER BY s.priority ASC,s.id DESC`, channelID).Scan(&specs).Error
	if err != nil {
		return PriceSyncPreview{}, err
	}
	return buildPriceSyncRows(specs, prices), nil
}

// PreviewUpstreamPricing fetches upstream prices and compares them with
// this channel's current supply prices without writing anything.
func PreviewUpstreamPricing(ctx context.Context, db *gorm.DB, channelID int64) (PriceSyncPreview, error) {
	return priceSyncPreview(ctx, db, channelID)
}

// ApplyUpstreamPricing re-fetches upstream prices server-side (client-sent
// prices are never trusted) and writes the selected specs' supply prices.
func ApplyUpstreamPricing(ctx context.Context, db *gorm.DB, channelID int64, specIDs []string) (int, error) {
	if len(specIDs) == 0 || len(specIDs) > 500 {
		return 0, ErrInput
	}
	selected := map[int64]bool{}
	for _, raw := range specIDs {
		id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil || id <= 0 {
			return 0, ErrInput
		}
		selected[id] = true
	}
	preview, err := priceSyncPreview(ctx, db, channelID)
	if err != nil {
		return 0, err
	}
	applied := 0
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, row := range preview.Items {
			if !selected[row.SpecID] || !row.Selectable {
				continue
			}
			if row.modelPriceID == 0 {
				if err := ensureModelPrice(tx, row.AppCode, row.PublicModel); err != nil {
					return err
				}
				var priceRow struct{ ID int64 }
				if err := tx.Table("model_price").Select("id").
					Where("app_code=? AND public_model=?", row.AppCode, row.PublicModel).
					Take(&priceRow).Error; err != nil {
					return err
				}
				row.modelPriceID = priceRow.ID
			}
			var result *gorm.DB
			if row.newSupplyJSON != "" {
				// Usage supply lives in supply_price_json (per-1k floats);
				// the integer default_supply fallback stays as configured.
				result = tx.Exec(`UPDATE model_price SET supply_price_json=? WHERE id=?`,
					row.newSupplyJSON, row.modelPriceID)
			} else {
				result = tx.Exec(`UPDATE model_price SET default_supply=? WHERE id=?`,
					row.newDefaultSupply, row.modelPriceID)
			}
			if result.Error != nil {
				return result.Error
			}
			applied += int(result.RowsAffected)
		}
		if applied == 0 {
			return ErrInput
		}
		return nil
	})
	return applied, err
}
