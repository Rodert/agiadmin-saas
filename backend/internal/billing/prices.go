package billing

import (
	"context"
	"regexp"

	"agiadmin/backend/internal/modelhub"
	"gorm.io/gorm"
)

// Image prices come from the model hub (deduplicated per public model);
// this package only owns the price_rule overrides.
type ImagePrice struct {
	SpecID   int64  `json:"spec_id"`
	Model    string `json:"model"`
	SpecCode string `json:"spec_code"`
	Retail   string `json:"retail_points"`
}

// Prices are per generated image.
func ImagePrices(ctx context.Context, db *gorm.DB, tenantID int64) ([]ImagePrice, error) {
	models, err := modelhub.ListImageModels(ctx, db, tenantID, false)
	if err != nil {
		return nil, err
	}
	prices := make([]ImagePrice, 0, len(models))
	for _, model := range models {
		if !model.Priced {
			continue // unpriced models stay hidden from users
		}
		prices = append(prices, ImagePrice{SpecID: model.SpecID, Model: model.Model, SpecCode: model.SpecCode, Retail: model.Retail})
	}
	return prices, nil
}

type AdminImagePrice struct {
	SpecID   int64   `json:"spec_id,string"`
	Model    string  `json:"model"`
	SpecCode string  `json:"spec_code"`
	Retail   string  `json:"retail_points"`
	Supply   *string `json:"supply_points,omitempty"`
}

func AdminImagePrices(ctx context.Context, db *gorm.DB, scopeID int64) ([]AdminImagePrice, error) {
	models, err := modelhub.ListImageModels(ctx, db, scopeID, scopeID == 0)
	if err != nil {
		return nil, err
	}
	prices := make([]AdminImagePrice, 0, len(models))
	for _, model := range models {
		prices = append(prices, AdminImagePrice{
			SpecID: model.SpecID, Model: model.Model, SpecCode: model.SpecCode,
			Retail: model.Retail, Supply: model.Supply,
		})
	}
	return prices, nil
}

var points = regexp.MustCompile("^[0-9]{1,16}([.][0-9]{1,4})?$")

type PriceSettings struct {
	Supply *string `json:"supply_points"`
	Retail *string `json:"retail_points"`
}

func SetImagePrice(ctx context.Context, db *gorm.DB, scope, specID int64, settings PriceSettings) error {
	if settings.Retail == nil || !points.MatchString(*settings.Retail) {
		return ErrInput
	}
	if settings.Supply != nil && (scope != 0 || !points.MatchString(*settings.Supply)) {
		return ErrInput
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		modelPriceID, err := modelhub.ImageModelPriceID(ctx, tx, specID)
		if err != nil {
			if err == modelhub.ErrNoRoute {
				return gorm.ErrRecordNotFound
			}
			return err
		}
		scopeType := "tenant"
		if scope == 0 {
			scopeType = "platform"
		}
		update := func(kind, value string) error {
			return tx.Exec(`INSERT INTO price_rule (scope,scope_id,model_price_id,price_kind,value) VALUES (?,?,?,?,?)
 ON DUPLICATE KEY UPDATE value=?,revision=revision+1`, scopeType, scope, modelPriceID, kind, value, value).Error
		}
		if settings.Supply != nil {
			if err := update("supply", *settings.Supply); err != nil {
				return err
			}
		}
		return update("retail", *settings.Retail)
	})
}
