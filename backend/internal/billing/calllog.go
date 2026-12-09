package billing

import (
	"context"
	"time"

	"gorm.io/gorm"
)

// CallLog is one call detail row: time, tenant, user, API key, model, the
// actual channel that served it, billing mode, usage, supply/retail points,
// status, duration and request id.
type CallLog struct {
	ID             int64      `json:"id,string"`
	ConsumeNo      string     `json:"consume_no"`
	RequestID      string     `json:"request_id"`
	TenantID       int64      `json:"tenant_id,string"`
	TenantName     string     `json:"tenant_name"`
	TenantSN       string     `json:"tenant_sn"`
	UserID         int64      `json:"user_id,string"`
	UserAccount    string     `json:"user_account"`
	APIKeyID       *int64     `json:"api_key_id,string,omitempty"`
	APIKeyName     string     `json:"api_key_name,omitempty"`
	AppCode        string     `json:"app_code"`
	Model          string     `json:"model"`
	PublicModel    string     `json:"public_model"`
	UpstreamModel  string     `json:"upstream_model"`
	ChannelID      int64      `json:"channel_id,string"`
	SpecID         int64      `json:"spec_id,string"`
	ChannelCode    string     `json:"channel_code,omitempty"`
	ChannelName    string     `json:"channel_name,omitempty"`
	ProviderType   string     `json:"provider_type,omitempty"`
	RouteAttempts  string     `json:"route_attempts,omitempty"`
	BillingMode    string     `json:"billing_mode"`
	InputTokens    int64      `json:"input_tokens"`
	OutputTokens   int64      `json:"output_tokens"`
	CacheTokens    int64      `json:"cache_tokens"`
	ThinkingTokens int64      `json:"thinking_tokens"`
	ToolTokens     int64      `json:"tool_tokens"`
	Quantity       int        `json:"quantity"`
	SupplyPoints   string     `json:"supply_points"`
	RetailPoints   string     `json:"retail_points"`
	Status         string     `json:"status"`
	BillingStatus  string     `json:"billing_status"`
	DurationMS     int64      `json:"duration_ms"`
	CreatedAt      time.Time  `json:"created_at"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
}

// CallLogFilter narrows the call detail list. TenantID 0 means all tenants
// (platform scope only; the handler forces the tenant scope otherwise).
type CallLogFilter struct {
	TenantID  int64
	UserID    int64
	APIKeyID  int64
	ChannelID int64
	Model     string
	Status    string
	AppCode   string
	From      *time.Time
	To        *time.Time
	Page      int
	PageSize  int
}

type CallLogPage struct {
	Items    []CallLog `json:"items"`
	Total    int64     `json:"total"`
	Page     int       `json:"page"`
	PageSize int       `json:"page_size"`
}

// CallLogs returns one page of call details, newest first. Filtering is
// backed by the idx_call_* indexes on consumption_log.
func CallLogs(ctx context.Context, db *gorm.DB, filter CallLogFilter) (CallLogPage, error) {
	if filter.Page < 1 {
		filter.Page = 1
	}
	if filter.PageSize < 1 || filter.PageSize > 200 {
		filter.PageSize = 20
	}
	query := db.WithContext(ctx).Table("consumption_log c")
	if filter.TenantID > 0 {
		query = query.Where("c.tenant_id=?", filter.TenantID)
	}
	if filter.UserID > 0 {
		query = query.Where("c.user_id=?", filter.UserID)
	}
	if filter.APIKeyID > 0 {
		query = query.Where("c.api_key_id=?", filter.APIKeyID)
	}
	if filter.ChannelID > 0 {
		query = query.Where("c.channel_id=?", filter.ChannelID)
	}
	if filter.Model != "" {
		query = query.Where("c.public_model=?", filter.Model)
	}
	if filter.Status != "" {
		query = query.Where("c.run_status=?", filter.Status)
	}
	if filter.AppCode != "" {
		query = query.Where("c.app_code=?", filter.AppCode)
	}
	if filter.From != nil {
		query = query.Where("c.created_at>=?", *filter.From)
	}
	if filter.To != nil {
		query = query.Where("c.created_at<?", *filter.To)
	}
	page := CallLogPage{Items: []CallLog{}, Page: filter.Page, PageSize: filter.PageSize}
	if err := query.Count(&page.Total).Error; err != nil {
		return page, err
	}
	err := query.
		Select(`c.id,c.consume_no,COALESCE(NULLIF(c.request_id,''),c.consume_no) AS request_id,
		 c.tenant_id,t.name AS tenant_name,t.sn AS tenant_sn,c.user_id,u.account AS user_account,
		 c.api_key_id,COALESCE(k.name,'') AS api_key_name,c.app_code,
		 c.public_model AS model,c.public_model,c.upstream_model,c.channel_id,c.spec_id,
		 COALESCE(CAST(c.route_attempts AS CHAR),'') AS route_attempts,c.billing_mode,
		 c.input_tokens,c.output_tokens,c.cache_tokens,c.thinking_tokens,c.tool_tokens,c.quantity,
		 c.tenant_actual AS supply_points,c.user_actual AS retail_points,
		 c.run_status AS status,c.billing_status,c.duration_ms,c.created_at,c.finished_at`).
		Joins("JOIN tenant t ON t.id=c.tenant_id").
		Joins("JOIN user u ON u.tenant_id=c.tenant_id AND u.id=c.user_id").
		Joins("LEFT JOIN api_key k ON k.id=c.api_key_id").
		Order("c.created_at DESC,c.id DESC").
		Offset((filter.Page - 1) * filter.PageSize).Limit(filter.PageSize).
		Scan(&page.Items).Error
	return page, err
}

// CallLogOption is one searchable dropdown entry.
type CallLogOption struct {
	ID       int64  `json:"id,string,omitempty"`
	Label    string `json:"label"`
	SN       string `json:"sn,omitempty"`
	Hint     string `json:"hint,omitempty"`
	TenantID int64  `json:"tenant_id,string,omitempty"`
	UserID   int64  `json:"user_id,string,omitempty"`
	Model    string `json:"model,omitempty"`
}

// CallLogOptions backs the searchable filter dropdowns. tenantScope > 0
// restricts users and API keys to that tenant and hides other tenants.
type CallLogOptions struct {
	Tenants []CallLogOption `json:"tenants"`
	Users   []CallLogOption `json:"users"`
	APIKeys []CallLogOption `json:"api_keys"`
	Models  []CallLogOption `json:"models"`
}

func CallLogOptionsFor(ctx context.Context, db *gorm.DB, tenantScope int64, search string) (CallLogOptions, error) {
	options := CallLogOptions{Tenants: []CallLogOption{}, Users: []CallLogOption{}, APIKeys: []CallLogOption{}, Models: []CallLogOption{}}
	like := "%" + search + "%"
	tenants := db.WithContext(ctx).Table("tenant").Select("id,name AS label,sn").Order("id DESC").Limit(50)
	if tenantScope > 0 {
		tenants = tenants.Where("id=?", tenantScope)
	}
	if search != "" {
		tenants = tenants.Where("INSTR(name,?)>0 OR INSTR(sn,?)>0", search, search)
	}
	if err := tenants.Scan(&options.Tenants).Error; err != nil {
		return options, err
	}
	users := db.WithContext(ctx).Table("user").Select("id,account AS label,tenant_id").Order("id DESC").Limit(50)
	if tenantScope > 0 {
		users = users.Where("tenant_id=?", tenantScope)
	}
	if search != "" {
		users = users.Where("account LIKE ?", like)
	}
	if err := users.Scan(&options.Users).Error; err != nil {
		return options, err
	}
	keys := db.WithContext(ctx).Table("api_key").
		Select("id,CONCAT(name,' (',key_hint,')') AS label,key_hint AS hint,tenant_id,user_id").
		Order("id DESC").Limit(50)
	if tenantScope > 0 {
		keys = keys.Where("tenant_id=?", tenantScope)
	}
	if search != "" {
		keys = keys.Where("name LIKE ? OR key_hint LIKE ?", like, like)
	}
	if err := keys.Scan(&options.APIKeys).Error; err != nil {
		return options, err
	}
	models := db.WithContext(ctx).Table("consumption_log").
		Select("public_model AS model,public_model AS label").
		Where("public_model<>''").Group("public_model").Order("public_model").Limit(50)
	if tenantScope > 0 {
		models = models.Where("tenant_id=?", tenantScope)
	}
	if search != "" {
		models = models.Where("public_model LIKE ?", like)
	}
	err := models.Scan(&options.Models).Error
	return options, err
}
