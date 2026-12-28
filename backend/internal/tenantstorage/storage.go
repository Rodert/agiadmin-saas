// Package tenantstorage is the platform-admin read model over each
// tenant's storage configuration (tenant_storage_config), usage and
// retention/cleanup settings, joined with the tenant list.
//
// Tenants configure their own object storage (R2/OSS/S3) in the
// tenant console; the secret is stored AES-GCM encrypted (see
// config.go) and generated assets are uploaded to the tenant bucket
// by the worker. This read model reports the real provider/endpoint/
// bucket with the access key masked; a secret value must never be
// returned, only MaskSecret output and a configured flag.
//
// Every platform view is audited: List writes one content_access_log
// row per returned tenant (resource_type='tenant_storage') in the
// same call, and fails rather than returning unaudited data. The
// generic operation log written by the admin guard is additional.
package tenantstorage

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
)

var ErrInput = errors.New("invalid tenant storage query")

// Defaults mirror tenant_storage_config column defaults, shown for
// tenants that never saved a config row.
const (
	DefaultQuotaBytes    int64 = 10737418240 // 10 GiB
	DefaultRetentionDays       = 30
)

type OSSStatus struct {
	Status           string `json:"status"` // configured | not_configured
	Provider         string `json:"provider"`
	Endpoint         string `json:"endpoint"`
	Bucket           string `json:"bucket"`
	AccessKeyMasked  string `json:"access_key_masked"`
	SecretConfigured bool   `json:"secret_configured"`
	PublicBaseURL    string `json:"public_base_url"`
	Region           string `json:"region"`
	PathStyle        bool   `json:"path_style"`
}

type Row struct {
	TenantID        int64      `json:"tenant_id"`
	TenantSN        string     `json:"tenant_sn"`
	TenantName      string     `json:"tenant_name"`
	TenantStatus    string     `json:"tenant_status"`
	ConfigStatus    string     `json:"config_status"` // configured | default
	QuotaBytes      int64      `json:"quota_bytes"`
	UsedBytes       int64      `json:"used_bytes"`
	UsagePercent    *float64   `json:"usage_percent"`
	RetentionDays   int        `json:"retention_days"`
	CleanupEnabled  bool       `json:"cleanup_enabled"` // retention cleanup executor not wired yet
	AssetsTotal     int64      `json:"assets_total"`
	AssetsPending   int64      `json:"assets_pending_transfer"`
	AssetsFailed    int64      `json:"assets_failed_transfer"`
	ConfigUpdatedAt *time.Time `json:"config_updated_at"`
	OSS             OSSStatus  `json:"oss"`
}

type Page struct {
	Items    []Row `json:"items"`
	Total    int64 `json:"total"`
	Page     int   `json:"page"`
	PageSize int   `json:"page_size"`
}

type Query struct {
	TenantID int64
	Search   string // matches tenant name or sn
	Page     int
	PageSize int
	// Audit identifies the viewing platform admin; required.
	AdminID int64
	Reason  string
}

type Service struct{ DB *gorm.DB }

// MaskSecret renders a credential for display: first 4 and last 2
// characters only, and nothing at all for short values.
func MaskSecret(value string) string {
	value = strings.TrimSpace(value)
	if len(value) <= 8 {
		if value == "" {
			return ""
		}
		return "****"
	}
	return value[:4] + "****" + value[len(value)-2:]
}

func (s *Service) List(ctx context.Context, q Query) (Page, error) {
	if q.AdminID <= 0 || q.TenantID < 0 || len(q.Search) > 100 || len(q.Reason) > 255 {
		return Page{}, ErrInput
	}
	if q.Page <= 0 {
		q.Page = 1
	}
	if q.PageSize <= 0 {
		q.PageSize = 20
	}
	if q.PageSize > 200 {
		return Page{}, ErrInput
	}
	reason := strings.TrimSpace(q.Reason)
	if reason == "" {
		reason = "平台查看租户存储配置"
	}

	where := []string{"1=1"}
	args := []any{}
	if q.TenantID > 0 {
		where = append(where, "t.id=?")
		args = append(args, q.TenantID)
	}
	if search := strings.TrimSpace(q.Search); search != "" {
		where = append(where, "(t.name LIKE ? OR t.sn LIKE ?)")
		like := "%" + search + "%"
		args = append(args, like, like)
	}
	condition := strings.Join(where, " AND ")
	db := s.DB.WithContext(ctx)

	var total int64
	if err := db.Raw(`SELECT COUNT(*) FROM tenant t WHERE `+condition, args...).Scan(&total).Error; err != nil {
		return Page{}, err
	}
	var rows []struct {
		TenantID        int64
		TenantSN        string
		TenantName      string
		TenantStatus    string
		HasConfig       bool
		QuotaBytes      *int64
		UsedBytes       *int64
		RetentionDays   *int
		ConfigUpdatedAt *time.Time
		AssetsTotal     int64
		AssetsPending   int64
		AssetsFailed    int64
		Provider        *string
		Endpoint        *string
		Bucket          *string
		AccessKeyID     *string
		SecretCipher    []byte
		PublicBaseURL   *string
		Region          *string
		PathStyle       *bool
	}
	err := db.Raw(`
		SELECT t.id AS tenant_id, t.sn AS tenant_sn, t.name AS tenant_name, t.status AS tenant_status,
		  (sc.tenant_id IS NOT NULL) AS has_config,
		  sc.quota_bytes, sc.used_bytes, sc.retention_days, sc.updated_at AS config_updated_at,
		  sc.provider, sc.endpoint, sc.bucket, sc.access_key_id, sc.secret_cipher,
		  sc.public_base_url, sc.region, sc.path_style,
		  (SELECT COUNT(*) FROM task_asset a WHERE a.tenant_id=t.id) AS assets_total,
		  (SELECT COUNT(*) FROM task_asset a WHERE a.tenant_id=t.id AND a.transfer_status='pending') AS assets_pending,
		  (SELECT COUNT(*) FROM task_asset a WHERE a.tenant_id=t.id AND a.transfer_status='failed') AS assets_failed
		FROM tenant t
		LEFT JOIN tenant_storage_config sc ON sc.tenant_id=t.id
		WHERE `+condition+`
		ORDER BY t.id LIMIT ? OFFSET ?`,
		append(args, q.PageSize, (q.Page-1)*q.PageSize)...).Scan(&rows).Error
	if err != nil {
		return Page{}, err
	}

	items := make([]Row, 0, len(rows))
	for _, row := range rows {
		item := Row{
			TenantID: row.TenantID, TenantSN: row.TenantSN, TenantName: row.TenantName,
			TenantStatus: row.TenantStatus, ConfigStatus: "default",
			QuotaBytes: DefaultQuotaBytes, RetentionDays: DefaultRetentionDays,
			AssetsTotal: row.AssetsTotal, AssetsPending: row.AssetsPending,
			AssetsFailed: row.AssetsFailed, ConfigUpdatedAt: row.ConfigUpdatedAt,
			OSS: OSSStatus{Status: "not_configured", Region: "auto"},
		}
		if row.HasConfig {
			item.ConfigStatus = "configured"
			if row.QuotaBytes != nil {
				item.QuotaBytes = *row.QuotaBytes
			}
			if row.UsedBytes != nil {
				item.UsedBytes = *row.UsedBytes
			}
			if row.RetentionDays != nil {
				item.RetentionDays = *row.RetentionDays
			}
			stored := Config{SecretConfigured: len(row.SecretCipher) > 0}
			stored.Provider = deref(row.Provider)
			stored.Endpoint = deref(row.Endpoint)
			stored.Bucket = deref(row.Bucket)
			stored.AccessKeyID = deref(row.AccessKeyID)
			stored.PublicBaseURL = deref(row.PublicBaseURL)
			stored.Region = deref(row.Region)
			if row.PathStyle != nil {
				stored.PathStyle = *row.PathStyle
			}
			stored.Config = stored.Config.Normalize()
			item.OSS = OSSStatus{
				Status:           "not_configured",
				Provider:         stored.Provider,
				Endpoint:         stored.Endpoint,
				Bucket:           stored.Bucket,
				AccessKeyMasked:  MaskSecret(stored.AccessKeyID),
				SecretConfigured: stored.SecretConfigured,
				PublicBaseURL:    stored.PublicBaseURL,
				Region:           stored.Region,
				PathStyle:        stored.PathStyle,
			}
			if stored.Configured() {
				item.OSS.Status = "configured"
			}
		}
		if item.QuotaBytes > 0 {
			pct := float64(item.UsedBytes) / float64(item.QuotaBytes) * 100
			item.UsagePercent = &pct
		}
		items = append(items, item)
	}

	// Audit before returning: one row per tenant actually viewed.
	if len(items) > 0 {
		values := make([]string, 0, len(items))
		auditArgs := make([]any, 0, len(items)*4)
		for _, item := range items {
			values = append(values, "(?,?,?,?,?)")
			auditArgs = append(auditArgs, item.TenantID, q.AdminID, "tenant_storage", item.TenantID, reason)
		}
		if err := db.Exec(`INSERT INTO content_access_log (tenant_id,admin_id,resource_type,resource_id,reason) VALUES `+
			strings.Join(values, ","), auditArgs...).Error; err != nil {
			return Page{}, err
		}
	}
	return Page{Items: items, Total: total, Page: q.Page, PageSize: q.PageSize}, nil
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
