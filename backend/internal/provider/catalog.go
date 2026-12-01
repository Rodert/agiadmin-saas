package provider

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"
)

var ErrInput = errors.New("invalid provider catalog input")
var decimal = regexp.MustCompile(`^[0-9]{1,16}([.][0-9]{1,4})?$`)

type Channel struct {
	ID               int64  `json:"id,string"`
	Code             string `json:"code"`
	AppCode          string `json:"app_code"`
	ProviderType     string `json:"provider_type"`
	Endpoint         string `json:"endpoint"`
	Status           string `json:"status"`
	SecretConfigured bool   `json:"secret_configured"`
}

type ChannelInput struct {
	Code         string `json:"code"`
	AppCode      string `json:"app_code"`
	ProviderType string `json:"provider_type"`
	Endpoint     string `json:"endpoint"`
	SecretRef    string `json:"secret_ref"`
	Status       string `json:"status"`
}

type Spec struct {
	ID            int64  `json:"id,string"`
	ChannelID     int64  `json:"channel_id,string"`
	SpecCode      string `json:"spec_code"`
	Model         string `json:"model"`
	MeterUnit     string `json:"meter_unit"`
	Cost          string `json:"cost"`
	CostUnit      string `json:"cost_unit"`
	DefaultSupply string `json:"default_supply"`
	DefaultRetail string `json:"default_retail"`
	MaxQuantity   int    `json:"max_quantity"`
	Status        string `json:"status"`
}

type SpecInput struct {
	SpecCode      string `json:"spec_code"`
	Model         string `json:"model"`
	MeterUnit     string `json:"meter_unit"`
	Cost          string `json:"cost"`
	CostUnit      string `json:"cost_unit"`
	DefaultSupply string `json:"default_supply"`
	DefaultRetail string `json:"default_retail"`
	MaxQuantity   int    `json:"max_quantity"`
	Status        string `json:"status"`
}

func ListChannels(ctx context.Context, db *gorm.DB) ([]Channel, error) {
	result := []Channel{}
	err := db.WithContext(ctx).Table("channel").Select(`id,code,app_code,provider_type,endpoint,status,
 CASE WHEN secret_ref='' THEN 0 ELSE 1 END AS secret_configured`).Order("id DESC").Scan(&result).Error
	return result, err
}

func SaveChannel(ctx context.Context, db *gorm.DB, id int64, in ChannelInput) (Channel, error) {
	in.Code = strings.TrimSpace(in.Code)
	in.AppCode = strings.TrimSpace(in.AppCode)
	in.ProviderType = strings.TrimSpace(in.ProviderType)
	in.Endpoint = strings.TrimSpace(in.Endpoint)
	in.SecretRef = strings.TrimSpace(in.SecretRef)
	in.Status = strings.TrimSpace(in.Status)
	if utf8.RuneCountInString(in.Code) < 1 || utf8.RuneCountInString(in.Code) > 64 ||
		utf8.RuneCountInString(in.AppCode) < 1 || utf8.RuneCountInString(in.AppCode) > 64 ||
		utf8.RuneCountInString(in.ProviderType) < 1 || utf8.RuneCountInString(in.ProviderType) > 64 ||
		utf8.RuneCountInString(in.Endpoint) < 1 || utf8.RuneCountInString(in.Endpoint) > 512 ||
		utf8.RuneCountInString(in.SecretRef) > 255 || (in.Status != "active" && in.Status != "disabled") {
		return Channel{}, ErrInput
	}
	if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if id == 0 {
			return tx.Exec(`INSERT INTO channel (code,app_code,provider_type,endpoint,secret_ref,status) VALUES (?,?,?,?,?,?)`, in.Code, in.AppCode, in.ProviderType, in.Endpoint, in.SecretRef, in.Status).Error
		}
		updates := map[string]any{"code": in.Code, "app_code": in.AppCode, "provider_type": in.ProviderType, "endpoint": in.Endpoint, "status": in.Status}
		if in.SecretRef != "" {
			updates["secret_ref"] = in.SecretRef
		}
		return tx.Table("channel").Where("id=?", id).Updates(updates).Error
	}); err != nil {
		return Channel{}, err
	}
	var result Channel
	err := db.WithContext(ctx).Table("channel").Select(`id,code,app_code,provider_type,endpoint,status,
 CASE WHEN secret_ref='' THEN 0 ELSE 1 END AS secret_configured`).Where("id=?", id).Scan(&result).Error
	if id == 0 {
		var latest Channel
		err = db.WithContext(ctx).Table("channel").Select(`id,code,app_code,provider_type,endpoint,status,
 CASE WHEN secret_ref='' THEN 0 ELSE 1 END AS secret_configured`).Where("code=?", in.Code).Take(&latest).Error
		result = latest
	}
	return result, err
}

func ListSpecs(ctx context.Context, db *gorm.DB, channelID int64) ([]Spec, error) {
	result := []Spec{}
	err := db.WithContext(ctx).Table("channel_spec").Where("channel_id=?", channelID).
		Select("id,channel_id,spec_code,model,meter_unit,cost,cost_unit,default_supply,default_retail,max_quantity,status").Order("id DESC").Scan(&result).Error
	return result, err
}

func SaveSpec(ctx context.Context, db *gorm.DB, channelID, id int64, in SpecInput) (Spec, error) {
	in.SpecCode = strings.TrimSpace(in.SpecCode)
	in.Model = strings.TrimSpace(in.Model)
	in.MeterUnit = strings.TrimSpace(in.MeterUnit)
	in.Cost = strings.TrimSpace(in.Cost)
	in.CostUnit = strings.TrimSpace(in.CostUnit)
	in.DefaultSupply = strings.TrimSpace(in.DefaultSupply)
	in.DefaultRetail = strings.TrimSpace(in.DefaultRetail)
	in.Status = strings.TrimSpace(in.Status)
	if channelID <= 0 || utf8.RuneCountInString(in.SpecCode) < 1 || utf8.RuneCountInString(in.SpecCode) > 64 ||
		utf8.RuneCountInString(in.Model) < 1 || utf8.RuneCountInString(in.Model) > 120 ||
		utf8.RuneCountInString(in.MeterUnit) < 1 || utf8.RuneCountInString(in.MeterUnit) > 32 ||
		utf8.RuneCountInString(in.CostUnit) < 1 || utf8.RuneCountInString(in.CostUnit) > 24 ||
		!decimal.MatchString(in.Cost) || !decimal.MatchString(in.DefaultSupply) || !decimal.MatchString(in.DefaultRetail) ||
		in.MaxQuantity <= 0 || in.MaxQuantity > 10000 || (in.Status != "active" && in.Status != "disabled") {
		return Spec{}, ErrInput
	}
	if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var channelIDCheck int64
		if err := tx.Table("channel").Select("id").Where("id=?", channelID).Take(&channelIDCheck).Error; err != nil {
			return err
		}
		if id == 0 {
			return tx.Exec(`INSERT INTO channel_spec (channel_id,spec_code,model,meter_unit,cost,cost_unit,default_supply,default_retail,max_quantity,status)
 VALUES (?,?,?,?,?,?,?,?,?,?)`, channelID, in.SpecCode, in.Model, in.MeterUnit, in.Cost, in.CostUnit, in.DefaultSupply, in.DefaultRetail, in.MaxQuantity, in.Status).Error
		}
		return tx.Exec(`UPDATE channel_spec SET spec_code=?,model=?,meter_unit=?,cost=?,cost_unit=?,default_supply=?,default_retail=?,max_quantity=?,status=?
 WHERE id=? AND channel_id=?`, in.SpecCode, in.Model, in.MeterUnit, in.Cost, in.CostUnit, in.DefaultSupply, in.DefaultRetail, in.MaxQuantity, in.Status, id, channelID).Error
	}); err != nil {
		return Spec{}, err
	}
	var result Spec
	query := db.WithContext(ctx).Table("channel_spec").Select("id,channel_id,spec_code,model,meter_unit,cost,cost_unit,default_supply,default_retail,max_quantity,status")
	if id == 0 {
		err := query.Where("channel_id=? AND spec_code=?", channelID, in.SpecCode).Take(&result).Error
		return result, err
	}
	err := query.Where("id=? AND channel_id=?", id, channelID).Take(&result).Error
	return result, err
}
