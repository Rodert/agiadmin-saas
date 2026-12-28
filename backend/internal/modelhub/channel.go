package modelhub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
)

var ErrInput = errors.New("invalid provider catalog input")

// ErrVideoUnsupported: 视频应用尚未接通，类型选视频的模型明确拒绝导入，
// 不静默改成对话；等视频应用接通后放开（2026-12-28 用户确认）。
var ErrVideoUnsupported = errors.New("video app not supported yet")
var decimalPattern = regexp.MustCompile(`^[0-9]{1,16}([.][0-9]{1,4})?$`)

// Decimal accepts a JSON string or number for point prices.
type Decimal string

func (d *Decimal) UnmarshalJSON(data []byte) error {
	var s string
	if json.Unmarshal(data, &s) == nil {
		*d = Decimal(strings.TrimSpace(s))
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(data, &n); err != nil {
		return err
	}
	*d = Decimal(n.String())
	return nil
}
func (d Decimal) String() string { return string(d) }

// Channel is one upstream account (protocol + endpoint + key) serving many
// models. The key itself is never returned: only has_secret/secret_masked.
type Channel struct {
	ID               int64  `json:"id,string"`
	Code             string `json:"code"`
	Name             string `json:"name"`
	ProviderType     string `json:"provider_type"`
	Vendor           string `json:"vendor"` // alias of provider_type for protocol routing
	Remark           string `json:"remark"`
	Endpoint         string `json:"endpoint"`
	Status           string `json:"status"`
	HasSecret        bool   `json:"has_secret"`
	SecretConfigured bool   `json:"secret_configured"`
	SecretMasked     string `json:"secret_masked"`
	ModelCount       int64  `json:"model_count"`
}

type ChannelInput struct {
	Code         string `json:"code"`
	Name         string `json:"name"`
	AppCode      string `json:"app_code"` // legacy, ignored: app lives on the spec
	ProviderType string `json:"provider_type"`
	Vendor       string `json:"vendor"`
	Remark       string `json:"remark"`
	Endpoint     string `json:"endpoint"`
	SecretRef    string `json:"secret_ref"`
	Secret       string `json:"secret"`
	Status       string `json:"status"`
}

// ResolveSecret turns a stored secret_ref into the upstream key: an
// environment variable of that name wins, otherwise the stored value itself
// is the key entered in the admin console. "demo" is the local demo marker.
func ResolveSecret(secretRef string) string {
	secretRef = strings.TrimSpace(secretRef)
	if secretRef == "" || secretRef == "demo" {
		return secretRef
	}
	if value := os.Getenv(secretRef); value != "" {
		return value
	}
	return secretRef
}

// MaskSecret renders a key hint that never reveals the key.
func MaskSecret(secretRef string) string {
	secret := ResolveSecret(secretRef)
	if secret == "" {
		return ""
	}
	if len(secret) <= 8 {
		return "****"
	}
	return secret[:4] + "****" + secret[len(secret)-4:]
}

const channelColumns = `c.id,c.code,c.name,c.provider_type,c.provider_type AS vendor,c.remark,c.endpoint,c.status,
 CASE WHEN c.secret_ref='' THEN 0 ELSE 1 END AS has_secret,
 CASE WHEN c.secret_ref='' THEN 0 ELSE 1 END AS secret_configured,
 (SELECT COUNT(*) FROM channel_spec s WHERE s.channel_id=c.id) AS model_count`

type channelRow struct {
	Channel
	SecretRef string `gorm:"column:secret_ref" json:"-"`
}

func scanChannels(query *gorm.DB) ([]Channel, error) {
	rows := []channelRow{}
	if err := query.Select(channelColumns + ",c.secret_ref").Scan(&rows).Error; err != nil {
		return nil, err
	}
	result := make([]Channel, 0, len(rows))
	for _, row := range rows {
		row.SecretMasked = MaskSecret(row.SecretRef)
		result = append(result, row.Channel)
	}
	return result, nil
}

func ListChannels(ctx context.Context, db *gorm.DB) ([]Channel, error) {
	return scanChannels(db.WithContext(ctx).Table("channel c").Order("c.id DESC"))
}

func GetChannel(ctx context.Context, db *gorm.DB, id int64) (Channel, error) {
	items, err := scanChannels(db.WithContext(ctx).Table("channel c").Where("c.id=?", id))
	if err != nil {
		return Channel{}, err
	}
	if len(items) == 0 {
		return Channel{}, gorm.ErrRecordNotFound
	}
	return items[0], nil
}

// channelSecret is the internal view used to call the upstream.
type channelSecret struct {
	ID           int64
	ProviderType string
	Endpoint     string
	SecretRef    string
	Status       string
}

func loadChannelSecret(ctx context.Context, db *gorm.DB, id int64) (channelSecret, error) {
	var row channelSecret
	err := db.WithContext(ctx).Table("channel").
		Select("id,provider_type,endpoint,secret_ref,status").Where("id=?", id).Take(&row).Error
	return row, err
}

// ValidProviderType is the closed set of upstream protocols. "demo" is
// the local seed channel only.
func ValidProviderType(providerType string) bool {
	switch strings.ToLower(strings.TrimSpace(providerType)) {
	case "openai", "claude", "grok", "deepseek", "demo":
		return true
	}
	return false
}

func SaveChannel(ctx context.Context, db *gorm.DB, id int64, in ChannelInput) (Channel, error) {
	in.Code = strings.TrimSpace(in.Code)
	in.Name = strings.TrimSpace(in.Name)
	in.ProviderType = strings.ToLower(strings.TrimSpace(in.ProviderType))
	if in.ProviderType == "" {
		in.ProviderType = strings.ToLower(strings.TrimSpace(in.Vendor))
	}
	in.Remark = strings.TrimSpace(in.Remark)
	in.Endpoint = strings.TrimSpace(in.Endpoint)
	secret := strings.TrimSpace(in.Secret)
	if secret == "" {
		secret = strings.TrimSpace(in.SecretRef)
	}
	in.Status = strings.TrimSpace(in.Status)
	if in.Status == "" {
		in.Status = "active"
	}
	if in.Name == "" {
		in.Name = in.Code
	}
	if utf8.RuneCountInString(in.Code) < 1 || utf8.RuneCountInString(in.Code) > 64 ||
		utf8.RuneCountInString(in.Name) > 120 ||
		!ValidProviderType(in.ProviderType) ||
		utf8.RuneCountInString(in.Remark) > 255 ||
		utf8.RuneCountInString(in.Endpoint) < 1 || utf8.RuneCountInString(in.Endpoint) > 512 ||
		utf8.RuneCountInString(secret) > 512 || (in.Status != "active" && in.Status != "disabled") {
		return Channel{}, ErrInput
	}
	if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if id == 0 {
			return tx.Exec(`INSERT INTO channel (code,name,provider_type,remark,endpoint,secret_ref,status)
			 VALUES (?,?,?,?,?,?,?)`, in.Code, in.Name, in.ProviderType, in.Remark, in.Endpoint, secret, in.Status).Error
		}
		updates := map[string]any{"code": in.Code, "name": in.Name, "provider_type": in.ProviderType,
			"remark": in.Remark, "endpoint": in.Endpoint, "status": in.Status}
		if secret != "" { // empty keeps the stored key
			updates["secret_ref"] = secret
		}
		result := tx.Table("channel").Where("id=?", id).Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			var exists int64
			if err := tx.Table("channel").Where("id=?", id).Count(&exists).Error; err != nil {
				return err
			}
			if exists == 0 {
				return gorm.ErrRecordNotFound
			}
		}
		return nil
	}); err != nil {
		return Channel{}, err
	}
	if id == 0 {
		var row struct{ ID int64 }
		if err := db.WithContext(ctx).Table("channel").Select("id").Where("code=?", in.Code).Take(&row).Error; err != nil {
			return Channel{}, err
		}
		id = row.ID
	}
	return GetChannel(ctx, db, id)
}

// Spec is one channel-model relation: mapping, scheduling and on/off only.
// Pricing lives in model_price (one price per model, shared by channels).
type Spec struct {
	ID                  int64      `json:"id,string"`
	ChannelID           int64      `json:"channel_id,string"`
	AppCode             string     `json:"app_code"`
	Capability          string     `json:"capability"` // alias of app_code
	SpecCode            string     `json:"spec_code"`
	Model               string     `json:"model"`
	PublicModel         string     `json:"public_model"`
	UpstreamModel       string     `json:"upstream_model"`
	Priority            int        `json:"priority"`
	Weight              int        `json:"weight"`
	HealthStatus        string     `json:"health_status"`
	ConsecutiveFailures int        `json:"consecutive_failures"`
	CooldownUntil       *time.Time `json:"cooldown_until,omitempty"`
	Status              string     `json:"status"`
}

type SpecInput struct {
	SpecCode      string `json:"spec_code"`
	Model         string `json:"model"`
	PublicModel   string `json:"public_model"`
	UpstreamModel string `json:"upstream_model"`
	AppCode       string `json:"app_code"`
	Capability    string `json:"capability"`
	Priority      *int   `json:"priority"`
	Weight        *int   `json:"weight"`
	Status        string `json:"status"`
}

// normalize fills defaults shared by spec CRUD and model import.
func (in *SpecInput) normalize() error {
	in.SpecCode = strings.TrimSpace(in.SpecCode)
	in.PublicModel = strings.TrimSpace(in.PublicModel)
	if in.PublicModel == "" {
		in.PublicModel = strings.TrimSpace(in.Model)
	}
	in.Model = in.PublicModel
	in.UpstreamModel = strings.TrimSpace(in.UpstreamModel)
	if in.UpstreamModel == "" {
		in.UpstreamModel = in.PublicModel
	}
	in.AppCode = strings.TrimSpace(in.AppCode)
	if in.AppCode == "" {
		in.AppCode = strings.TrimSpace(in.Capability)
	}
	if in.AppCode == "" {
		in.AppCode = "chat"
	}
	// 手动选择的类型以用户选择为准导入；视频应用未接通时明确拒绝，
	// 不静默改成对话。其他未知类型同样拒绝。
	if in.AppCode == "video" {
		return ErrVideoUnsupported
	}
	if in.AppCode != "chat" && in.AppCode != "image" {
		return ErrInput
	}
	in.Capability = in.AppCode
	if in.Priority == nil {
		priority := 100
		in.Priority = &priority
	}
	if in.Weight == nil {
		weight := 1
		in.Weight = &weight
	}
	in.Status = strings.TrimSpace(in.Status)
	if in.Status == "" {
		in.Status = "active"
	}
	if in.SpecCode == "" {
		in.SpecCode = specCodeFor(in.AppCode, in.PublicModel)
	}
	if utf8.RuneCountInString(in.SpecCode) < 1 || utf8.RuneCountInString(in.SpecCode) > 64 ||
		utf8.RuneCountInString(in.PublicModel) < 1 || utf8.RuneCountInString(in.PublicModel) > 160 ||
		utf8.RuneCountInString(in.UpstreamModel) < 1 || utf8.RuneCountInString(in.UpstreamModel) > 160 ||
		utf8.RuneCountInString(in.AppCode) < 1 || utf8.RuneCountInString(in.AppCode) > 64 ||
		*in.Priority < 0 || *in.Priority > 100000 || *in.Weight <= 0 || *in.Weight > 100000 ||
		(in.Status != "active" && in.Status != "disabled") {
		return ErrInput
	}
	return nil
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func specCodeFor(appCode, publicModel string) string {
	code := nonSlug.ReplaceAllString(strings.ToLower(appCode+"-"+publicModel), "-")
	code = strings.Trim(code, "-")
	if len(code) > 56 {
		code = strings.Trim(code[:56], "-")
	}
	if code == "" {
		code = "model"
	}
	sum := 0
	for _, r := range publicModel {
		sum = sum*31 + int(r)
	}
	return fmt.Sprintf("%s-%s", code, strconv.FormatInt(int64(sum&0xffff), 36))
}

const specColumns = `id,channel_id,app_code,app_code AS capability,spec_code,
 public_model AS model,public_model,upstream_model,
 priority,weight,health_status,consecutive_failures,cooldown_until,status`

func ListSpecs(ctx context.Context, db *gorm.DB, channelID int64) ([]Spec, error) {
	result := []Spec{}
	err := db.WithContext(ctx).Table("channel_spec").Where("channel_id=?", channelID).
		Select(specColumns).Order("priority ASC,id DESC").Scan(&result).Error
	return result, err
}

func getSpec(ctx context.Context, db *gorm.DB, channelID, id int64) (Spec, error) {
	var result Spec
	err := db.WithContext(ctx).Table("channel_spec").Select(specColumns).
		Where("id=? AND channel_id=?", id, channelID).Take(&result).Error
	return result, err
}

// ensureModelPrice creates the model's price row with defaults if missing;
// an existing price (shared by other channels) is never overwritten here.
func ensureModelPrice(tx *gorm.DB, appCode, publicModel string) error {
	mode, maxQuantity := BillingUsage, 1
	if appCode == "image" {
		mode, maxQuantity = BillingPerImage, 4
	}
	return tx.Exec(`INSERT IGNORE INTO model_price (app_code,public_model,billing_mode,max_quantity)
	 VALUES (?,?,?,?)`, appCode, publicModel, mode, maxQuantity).Error
}

// SaveSpec creates or updates one channel-model relation. The same public
// model may exist on other channels; the scheduler chooses between routes.
func SaveSpec(ctx context.Context, db *gorm.DB, channelID, id int64, in SpecInput) (Spec, error) {
	if channelID <= 0 {
		return Spec{}, ErrInput
	}
	if err := in.normalize(); err != nil {
		return Spec{}, err
	}
	var savedID int64
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var channelIDCheck int64
		if err := tx.Table("channel").Select("id").Where("id=?", channelID).Take(&channelIDCheck).Error; err != nil {
			return err
		}
		var err error
		savedID, err = upsertSpec(tx, channelID, id, in)
		return err
	})
	if err != nil {
		return Spec{}, err
	}
	return getSpec(ctx, db, channelID, savedID)
}

// upsertSpec inserts (id=0), updates by id, or updates the same
// channel+app+public_model relation on re-import. Renaming the public
// model carries its price row over when no other route uses the old name.
func upsertSpec(tx *gorm.DB, channelID, id int64, in SpecInput) (int64, error) {
	if id == 0 {
		var existing struct{ ID int64 }
		err := tx.Table("channel_spec").Select("id").
			Where("channel_id=? AND app_code=? AND public_model=?", channelID, in.AppCode, in.PublicModel).
			Take(&existing).Error
		if err == nil {
			id = existing.ID
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, err
		}
	}
	if id == 0 {
		result := tx.Exec(`INSERT INTO channel_spec
		 (channel_id,app_code,spec_code,public_model,upstream_model,priority,weight,status)
		 VALUES (?,?,?,?,?,?,?,?)`,
			channelID, in.AppCode, in.SpecCode, in.PublicModel, in.UpstreamModel,
			*in.Priority, *in.Weight, in.Status)
		if result.Error != nil {
			return 0, result.Error
		}
		var row struct{ ID int64 }
		if err := tx.Table("channel_spec").Select("id").
			Where("channel_id=? AND spec_code=?", channelID, in.SpecCode).Take(&row).Error; err != nil {
			return 0, err
		}
		return row.ID, ensureModelPrice(tx, in.AppCode, in.PublicModel)
	}
	var old struct {
		AppCode     string
		PublicModel string
	}
	if err := tx.Table("channel_spec").Select("app_code,public_model").
		Where("id=? AND channel_id=?", id, channelID).Take(&old).Error; err != nil {
		return 0, err
	}
	result := tx.Exec(`UPDATE channel_spec SET app_code=?,spec_code=?,public_model=?,upstream_model=?,
	 priority=?,weight=?,status=? WHERE id=? AND channel_id=?`,
		in.AppCode, in.SpecCode, in.PublicModel, in.UpstreamModel,
		*in.Priority, *in.Weight, in.Status, id, channelID)
	if result.Error != nil {
		return 0, result.Error
	}
	if old.AppCode != in.AppCode || old.PublicModel != in.PublicModel {
		var others int64
		if err := tx.Table("channel_spec").
			Where("app_code=? AND public_model=?", old.AppCode, old.PublicModel).
			Count(&others).Error; err != nil {
			return 0, err
		}
		if others == 0 {
			// Carry the price to the new name unless that name is priced.
			if err := tx.Exec(`UPDATE IGNORE model_price SET app_code=?,public_model=?
			 WHERE app_code=? AND public_model=?`,
				in.AppCode, in.PublicModel, old.AppCode, old.PublicModel).Error; err != nil {
				return 0, err
			}
		}
	}
	return id, ensureModelPrice(tx, in.AppCode, in.PublicModel)
}
