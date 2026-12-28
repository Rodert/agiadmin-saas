package modelhub

import (
	"context"
	"encoding/json"
	"strings"

	"gorm.io/gorm"
)

// ModelPrice is the single price of one model (app_code+public_model),
// shared by every channel serving it. Managed on the pricing page only.
type ModelPrice struct {
	ID              int64  `json:"id,string"`
	AppCode         string `json:"app_code"`
	PublicModel     string `json:"public_model"`
	Model           string `json:"model"`
	BillingMode     string `json:"billing_mode"`
	DefaultSupply   string `json:"default_supply"`
	DefaultRetail   string `json:"default_retail"`
	PriceJSON       string `json:"price_json,omitempty"`
	SupplyPriceJSON string `json:"supply_price_json,omitempty"`
	MaxQuantity     int    `json:"max_quantity"`
	// Priced is false when supply or retail is not above zero; such
	// models are hidden from users until priced here.
	Priced       bool   `json:"priced"`
	ChannelCount int64  `json:"channel_count"`
	Channels     string `json:"channels,omitempty"`
}

// PricingChannel is one channel selectable for upstream price sync.
type PricingChannel struct {
	ID         int64  `json:"id,string"`
	Code       string `json:"code"`
	Name       string `json:"name"`
	ModelCount int64  `json:"model_count"`
}

// PricingPage is the pricing management page data.
type PricingPage struct {
	Items    []ModelPrice     `json:"items"`
	Channels []PricingChannel `json:"channels"`
}

// ListModelPrices returns every priced model that has at least one route,
// plus the channels available for upstream price sync.
func ListModelPrices(ctx context.Context, db *gorm.DB) (PricingPage, error) {
	page := PricingPage{Items: []ModelPrice{}, Channels: []PricingChannel{}}
	err := db.WithContext(ctx).Raw(`SELECT p.id,p.app_code,p.public_model,p.public_model AS model,
	 p.billing_mode,p.default_supply,p.default_retail,
	 COALESCE(p.price_json,'{}') AS price_json,COALESCE(p.supply_price_json,'{}') AS supply_price_json,
	 p.max_quantity,COUNT(DISTINCT s.channel_id) AS channel_count,
	 GROUP_CONCAT(DISTINCT c.code ORDER BY c.code SEPARATOR ', ') AS channels
	 FROM model_price p
	 JOIN channel_spec s ON s.app_code=p.app_code AND s.public_model=p.public_model
	 JOIN channel c ON c.id=s.channel_id
	 GROUP BY p.id ORDER BY p.app_code,p.public_model`).Scan(&page.Items).Error
	if err != nil {
		return page, err
	}
	for i := range page.Items {
		item := &page.Items[i]
		item.Priced = ParseChatPrice(item.BillingMode, item.DefaultSupply, item.DefaultRetail,
			item.PriceJSON, item.SupplyPriceJSON).Priced()
	}
	err = db.WithContext(ctx).Raw(`SELECT c.id,c.code,c.name,
	 (SELECT COUNT(*) FROM channel_spec s WHERE s.channel_id=c.id) AS model_count
	 FROM channel c ORDER BY c.id DESC`).Scan(&page.Channels).Error
	return page, err
}

// ModelPriceInput is one pricing-page edit. Billing modes never cross
// between chat and image.
type ModelPriceInput struct {
	BillingMode     string          `json:"billing_mode"`
	DefaultSupply   Decimal         `json:"default_supply"`
	DefaultRetail   Decimal         `json:"default_retail"`
	PriceJSON       json.RawMessage `json:"price_json"`
	SupplyPriceJSON json.RawMessage `json:"supply_price_json"`
	MaxQuantity     int             `json:"max_quantity"`
}

// UpdateModelPrice writes one model's price by model_price id.
func UpdateModelPrice(ctx context.Context, db *gorm.DB, id int64, in ModelPriceInput) (ModelPrice, error) {
	var current ModelPrice
	err := db.WithContext(ctx).Table("model_price").
		Select("id,app_code,public_model,public_model AS model,billing_mode,default_supply,default_retail,COALESCE(price_json,'{}') AS price_json,COALESCE(supply_price_json,'{}') AS supply_price_json,max_quantity").
		Where("id=?", id).Take(&current).Error
	if err != nil {
		return ModelPrice{}, err
	}
	in.BillingMode = strings.TrimSpace(in.BillingMode)
	if in.BillingMode == "" {
		in.BillingMode = current.BillingMode
	}
	if in.DefaultSupply == "" {
		in.DefaultSupply = Decimal(current.DefaultSupply)
	}
	if in.DefaultRetail == "" {
		in.DefaultRetail = Decimal(current.DefaultRetail)
	}
	if in.MaxQuantity == 0 {
		in.MaxQuantity = current.MaxQuantity
	}
	if in.BillingMode != BillingUsage {
		in.PriceJSON = json.RawMessage(`{}`)
		in.SupplyPriceJSON = json.RawMessage(`{}`)
	}
	if !ValidBillingMode(current.AppCode, in.BillingMode) ||
		!decimalPattern.MatchString(in.DefaultSupply.String()) ||
		!decimalPattern.MatchString(in.DefaultRetail.String()) ||
		in.MaxQuantity <= 0 || in.MaxQuantity > 10000 ||
		(len(in.PriceJSON) > 0 && !json.Valid(in.PriceJSON)) ||
		(len(in.SupplyPriceJSON) > 0 && !json.Valid(in.SupplyPriceJSON)) {
		return ModelPrice{}, ErrInput
	}
	priceJSON := any(nil)
	if len(in.PriceJSON) > 0 {
		priceJSON = string(in.PriceJSON)
	}
	supplyPriceJSON := any(nil)
	if len(in.SupplyPriceJSON) > 0 {
		supplyPriceJSON = string(in.SupplyPriceJSON)
	}
	result := db.WithContext(ctx).Exec(`UPDATE model_price SET billing_mode=?,default_supply=?,
	 default_retail=?,price_json=COALESCE(?,price_json),
	 supply_price_json=COALESCE(?,supply_price_json),max_quantity=? WHERE id=?`,
		in.BillingMode, in.DefaultSupply.String(), in.DefaultRetail.String(),
		priceJSON, supplyPriceJSON, in.MaxQuantity, id)
	if result.Error != nil {
		return ModelPrice{}, result.Error
	}
	page, err := ListModelPrices(ctx, db)
	if err != nil {
		return ModelPrice{}, err
	}
	for _, item := range page.Items {
		if item.ID == id {
			return item, nil
		}
	}
	return current, nil
}
