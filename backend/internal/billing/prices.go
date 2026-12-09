package billing

import (
	"context"
	"regexp"

	"gorm.io/gorm"
)

type ImagePrice struct {
	SpecID   int64  `json:"spec_id"`
	Model    string `json:"model"`
	SpecCode string `json:"spec_code"`
	Retail   string `json:"retail_points"`
}

const activeSpecs = ` FROM channel_spec s JOIN channel c ON c.id=s.channel_id
 LEFT JOIN price_rule p ON p.scope='platform' AND p.scope_id=0 AND p.spec_id=s.id AND p.price_kind='retail'
 LEFT JOIN price_rule t ON t.scope='tenant' AND t.scope_id=? AND t.spec_id=s.id AND t.price_kind='retail'`
const activeImages = ` WHERE c.app_code='image' AND c.status='active' AND s.status='active' ORDER BY s.model,s.id`
const quoteColumns = `SELECT s.id AS spec_id,s.model,s.spec_code,COALESCE(t.value,p.value,s.default_retail) AS retail`

// Prices are for one generation using this model/spec. Output count is metadata.
func ImagePrices(ctx context.Context, db *gorm.DB, tenantID int64) ([]ImagePrice, error) {
	prices := []ImagePrice{}
	err := db.WithContext(ctx).Raw(quoteColumns+activeSpecs+activeImages, tenantID).Scan(&prices).Error
	return prices, err
}

type AdminImagePrice struct {
	SpecID   int64   `json:"spec_id,string"`
	Model    string  `json:"model"`
	SpecCode string  `json:"spec_code"`
	Retail   string  `json:"retail_points"`
	Supply   *string `json:"supply_points,omitempty"`
}

func AdminImagePrices(ctx context.Context, db *gorm.DB, scopeID int64) ([]AdminImagePrice, error) {
	query := quoteColumns + activeSpecs
	if scopeID == 0 {
		query = quoteColumns + ",COALESCE(sp.value,s.default_supply) AS supply" + activeSpecs +
			` LEFT JOIN price_rule sp ON sp.scope='platform' AND sp.scope_id=0 AND sp.spec_id=s.id AND sp.price_kind='supply'`
	}
	prices := []AdminImagePrice{}
	err := db.WithContext(ctx).Raw(query+activeImages, scopeID).Scan(&prices).Error
	return prices, err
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
		var id int64
		result := tx.Raw(`SELECT s.id FROM channel_spec s JOIN channel c ON c.id=s.channel_id
 WHERE s.id=? AND c.app_code='image' FOR UPDATE`, specID).Scan(&id)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		scopeType := "tenant"
		if scope == 0 {
			scopeType = "platform"
		}
		update := func(kind, value string) error {
			return tx.Exec(`INSERT INTO price_rule (scope,scope_id,spec_id,price_kind,value) VALUES (?,?,?,?,?)
 ON DUPLICATE KEY UPDATE value=?,revision=revision+1`, scopeType, scope, specID, kind, value, value).Error
		}
		if settings.Supply != nil {
			if err := update("supply", *settings.Supply); err != nil {
				return err
			}
		}
		return update("retail", *settings.Retail)
	})
}
