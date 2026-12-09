package modelhub

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

// AvailableModel is one externally visible model, deduplicated across the
// channels that serve it. SpecID is the representative (preferred) route.
type AvailableModel struct {
	ID            int64  `json:"id"`
	SpecID        int64  `json:"spec_id"`
	SpecCode      string `json:"spec_code"`
	Model         string `json:"model"`
	PublicModel   string `json:"public_model"`
	AppCode       string `json:"app_code"`
	Capability    string `json:"capability"`
	Vendor        string `json:"vendor"`
	ProviderType  string `json:"provider_type"`
	BillingMode   string `json:"billing_mode"`
	DefaultRetail string `json:"default_retail"`
	PriceJSON     string `json:"price_json,omitempty"`
	MaxQuantity   int    `json:"max_quantity"`
	ChannelCount  int64  `json:"channel_count"`
}

// representative routes: one row per (app_code, public_model), preferring a
// route that is not cooling down, then lowest priority / highest weight.
const representativeSpecs = `
 SELECT * FROM (
  SELECT s.id,s.spec_code,s.public_model,s.app_code,c.provider_type,
   COALESCE(p.id,0) AS model_price_id,
   COALESCE(p.billing_mode,IF(s.app_code='image','per_image','usage')) AS billing_mode,
   COALESCE(p.default_retail,0) AS default_retail,COALESCE(p.default_supply,0) AS default_supply,
   COALESCE(p.price_json,'{}') AS price_json,
   COALESCE(p.max_quantity,1) AS max_quantity,
   COUNT(*) OVER (PARTITION BY s.app_code,s.public_model) AS channel_count,
   ROW_NUMBER() OVER (PARTITION BY s.app_code,s.public_model
     ORDER BY (s.cooldown_until IS NOT NULL AND s.cooldown_until>UTC_TIMESTAMP(6)) ASC,
              s.priority ASC,s.weight DESC,s.id ASC) AS rn
  FROM channel_spec s JOIN channel c ON c.id=s.channel_id
  LEFT JOIN model_price p ON p.app_code=s.app_code AND p.public_model=s.public_model
  WHERE s.status='active' AND c.status='active'
 ) ranked WHERE rn=1`

// ListAvailableModels returns the deduplicated external model catalog.
func ListAvailableModels(ctx context.Context, db *gorm.DB) ([]AvailableModel, error) {
	result := []AvailableModel{}
	err := db.WithContext(ctx).Raw(`SELECT id,id AS spec_id,spec_code,public_model AS model,public_model,
	 app_code,app_code AS capability,provider_type AS vendor,provider_type,
	 billing_mode,default_retail,price_json,max_quantity,channel_count
	 FROM (` + representativeSpecs + `) models ORDER BY provider_type,public_model`).Scan(&result).Error
	return result, err
}

// ImageModel is one externally visible image model with tenant-resolved
// retail pricing (per image).
type ImageModel struct {
	SpecID       int64   `json:"spec_id"`
	ModelPriceID int64   `json:"model_price_id,string"`
	Model        string  `json:"model"`
	SpecCode     string  `json:"spec_code"`
	Retail       string  `json:"retail_points"`
	Supply       *string `json:"supply_points,omitempty"`
}

// ListImageModels returns deduplicated image models with price_rule
// overrides applied. Supply is only included for the platform scope (0).
func ListImageModels(ctx context.Context, db *gorm.DB, tenantID int64, includeSupply bool) ([]ImageModel, error) {
	supply := "NULL AS supply"
	if includeSupply {
		supply = `COALESCE((SELECT p.value FROM price_rule p WHERE p.scope='platform' AND p.scope_id=0 AND p.model_price_id=models.model_price_id AND p.price_kind='supply'),models.default_supply) AS supply`
	}
	result := []ImageModel{}
	err := db.WithContext(ctx).Raw(`SELECT models.id AS spec_id,models.model_price_id,models.public_model AS model,models.spec_code,
	 COALESCE((SELECT p.value FROM price_rule p WHERE p.scope='tenant' AND p.scope_id=? AND p.model_price_id=models.model_price_id AND p.price_kind='retail'),
	          (SELECT p.value FROM price_rule p WHERE p.scope='platform' AND p.scope_id=0 AND p.model_price_id=models.model_price_id AND p.price_kind='retail'),
	          models.default_retail) AS retail,`+supply+`
	 FROM (`+representativeSpecs+`) models WHERE models.app_code='image'
	 ORDER BY models.public_model,models.id`, tenantID).Scan(&result).Error
	return result, err
}

// ImageModelPriceID resolves the model_price row behind an image spec id
// (price overrides hang on the model, not the channel relation).
func ImageModelPriceID(ctx context.Context, db *gorm.DB, specID int64) (int64, error) {
	var row struct{ ID int64 }
	err := db.WithContext(ctx).Table("channel_spec s").
		Select("p.id").
		Joins("JOIN model_price p ON p.app_code=s.app_code AND p.public_model=s.public_model").
		Where("s.id=? AND s.app_code='image'", specID).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, ErrNoRoute
	}
	return row.ID, err
}

// ImagePublicModel resolves the external model behind a spec id a user
// picked from the image model list.
func ImagePublicModel(ctx context.Context, db *gorm.DB, specID int64) (string, error) {
	var row struct{ PublicModel string }
	err := db.WithContext(ctx).Table("channel_spec s").
		Select("s.public_model").
		Joins("JOIN channel c ON c.id=s.channel_id").
		Where("s.id=? AND s.app_code='image' AND s.status='active' AND c.status='active'", specID).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", ErrNoRoute
	}
	return row.PublicModel, err
}

// PickImageRoute selects the serving route for an image model and resolves
// its supply/retail points (price_rule overrides for this tenant).
func PickImageRoute(ctx context.Context, db *gorm.DB, tenantID int64, publicModel string, excludeSpecIDs []int64) (Route, error) {
	route, err := PickRoute(ctx, db, Query{AppCode: "image", PublicModel: publicModel, ExcludeSpecIDs: excludeSpecIDs})
	if err != nil {
		return Route{}, err
	}
	var prices struct{ Supply, Retail string }
	err = db.WithContext(ctx).Raw(`SELECT
	 COALESCE((SELECT p.value FROM price_rule p WHERE p.scope='platform' AND p.scope_id=0 AND p.model_price_id=? AND p.price_kind='supply'),?) AS supply,
	 COALESCE((SELECT p.value FROM price_rule p WHERE p.scope='tenant' AND p.scope_id=? AND p.model_price_id=? AND p.price_kind='retail'),
	          (SELECT p.value FROM price_rule p WHERE p.scope='platform' AND p.scope_id=0 AND p.model_price_id=? AND p.price_kind='retail'),?) AS retail`,
		route.ModelPriceID, route.DefaultSupply, tenantID, route.ModelPriceID, route.ModelPriceID, route.DefaultRetail).Scan(&prices).Error
	if err != nil {
		return Route{}, err
	}
	route.Supply, route.Retail = prices.Supply, prices.Retail
	return route, nil
}

// PricingFor returns the chat pricing of the currently preferred route, for
// pre-call balance estimates.
func PricingFor(ctx context.Context, db *gorm.DB, publicModel, providerType string) (ChatPrice, Route, error) {
	route, err := PickRoute(ctx, db, Query{AppCode: "chat", PublicModel: publicModel, ProviderType: providerType})
	if err != nil {
		return ChatPrice{}, Route{}, err
	}
	return routePricing(route), route, nil
}

func routePricing(route Route) ChatPrice {
	return ParseChatPrice(route.BillingMode, route.DefaultSupply, route.DefaultRetail, route.PriceJSON, route.SupplyPriceJSON)
}
