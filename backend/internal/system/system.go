// Package system contains the reusable, scope-aware administration primitives.
// Business modules keep their own data and call this package only for console
// permissions, system metadata, and audit records.
package system

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"time"

	"gorm.io/gorm"
)

var (
	ErrInput       = errors.New("invalid system input")
	ErrForbidden   = errors.New("system permission denied")
	ErrRoleMissing = errors.New("system role missing")
)

var codePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func ValidCode(value string) bool { return codePattern.MatchString(value) }

type Scope struct {
	Type string
	ID   int64
}

func PlatformScope() Scope { return Scope{Type: "platform", ID: 0} }

func TenantScope(id int64) Scope {
	return Scope{Type: "tenant", ID: id}
}

func (s Scope) Valid() bool {
	return (s.Type == "platform" && s.ID == 0) || (s.Type == "tenant" && s.ID > 0)
}

// MenuItem is one sidebar entry. Directory entries carry Children and have
// no route of their own; leaf entries are pages.
type MenuItem struct {
	Key       string     `json:"key"`
	Label     string     `json:"label"`
	Path      string     `json:"path"`
	Sort      int        `json:"-"`
	Children  []MenuItem `json:"children,omitempty"`
	Directory bool       `json:"-"`
}

type Role struct {
	ID          int64    `json:"id,string"`
	Code        string   `json:"code"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Status      string   `json:"status"`
	MenuKeys    []string `json:"menu_keys" gorm:"-"`
}

type RoleInput struct {
	Code        string   `json:"code"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Status      string   `json:"status"`
	MenuKeys    []string `json:"menu_keys"`
}

type Menu struct {
	ID         int64  `json:"id,string"`
	ParentID   *int64 `json:"parent_id,string,omitempty"`
	Key        string `json:"menu_key"`
	Name       string `json:"name"`
	RoutePath  string `json:"route_path"`
	Icon       string `json:"icon"`
	Permission string `json:"permission"`
	MenuType   string `json:"menu_type"`
	Sort       int    `json:"sort"`
	Visible    bool   `json:"visible"`
	Status     string `json:"status"`
}

type MenuInput struct {
	ParentID   json.Number `json:"parent_id"`
	Key        string      `json:"menu_key"`
	Name       string      `json:"name"`
	RoutePath  string      `json:"route_path"`
	Icon       string      `json:"icon"`
	Permission string      `json:"permission"`
	MenuType   string      `json:"menu_type"`
	Sort       int         `json:"sort"`
	Visible    *bool       `json:"visible"`
	Status     string      `json:"status"`
}

type OperationLog struct {
	ID            int64     `json:"id,string"`
	PrincipalType string    `json:"principal_type"`
	PrincipalID   int64     `json:"principal_id,string"`
	Account       string    `json:"account"`
	Module        string    `json:"module"`
	Action        string    `json:"action"`
	Method        string    `json:"method"`
	Path          string    `json:"path"`
	StatusCode    int       `json:"status_code"`
	DurationMS    int64     `json:"duration_ms"`
	Success       bool      `json:"success"`
	Message       string    `json:"message"`
	CreatedAt     time.Time `json:"created_at"`
}

type LoginLog struct {
	ID            int64     `json:"id,string"`
	PrincipalType string    `json:"principal_type"`
	PrincipalID   int64     `json:"principal_id,string"`
	Account       string    `json:"account"`
	IP            string    `json:"ip"`
	UserAgent     string    `json:"user_agent"`
	Success       bool      `json:"success"`
	Message       string    `json:"message"`
	CreatedAt     time.Time `json:"created_at"`
}

// OnlineUser is one live login session (one row per device/browser).
type OnlineUser struct {
	SessionID     int64     `json:"session_id,string"`
	TenantID      int64     `json:"tenant_id,string"`
	TenantName    string    `json:"tenant_name"`
	PrincipalType string    `json:"principal_type"`
	PrincipalID   int64     `json:"principal_id,string"`
	Account       string    `json:"account"`
	Device        string    `json:"device" gorm:"-"`
	IP            string    `json:"ip"`
	UserAgent     string    `json:"user_agent"`
	ExpiresAt     time.Time `json:"expires_at"`
	CreatedAt     time.Time `json:"created_at"`
}

// DeviceLabel parses a User-Agent into a short "OS Browser" label such as
// "Windows Chrome", "iPhone Safari" or "Android 微信".
func DeviceLabel(ua string) string {
	if strings.TrimSpace(ua) == "" {
		return "未知设备"
	}
	osName := "未知设备"
	switch {
	case strings.Contains(ua, "iPhone"):
		osName = "iPhone"
	case strings.Contains(ua, "iPad"):
		osName = "iPad"
	case strings.Contains(ua, "Android"):
		osName = "Android"
	case strings.Contains(ua, "Windows"):
		osName = "Windows"
	case strings.Contains(ua, "Macintosh") || strings.Contains(ua, "Mac OS"):
		osName = "macOS"
	case strings.Contains(ua, "Linux"):
		osName = "Linux"
	}
	browser := "浏览器"
	switch {
	case strings.Contains(ua, "MicroMessenger"):
		browser = "微信"
	case strings.Contains(ua, "AlipayClient"):
		browser = "支付宝"
	case strings.Contains(ua, "DingTalk"):
		browser = "钉钉"
	case strings.Contains(ua, "Edg/") || strings.Contains(ua, "Edge/"):
		browser = "Edge"
	case strings.Contains(ua, "OPR/") || strings.Contains(ua, "Opera"):
		browser = "Opera"
	case strings.Contains(ua, "SamsungBrowser"):
		browser = "Samsung 浏览器"
	case strings.Contains(ua, "QQBrowser"):
		browser = "QQ 浏览器"
	case strings.Contains(ua, "Firefox") || strings.Contains(ua, "FxiOS"):
		browser = "Firefox"
	case strings.Contains(ua, "CriOS") || strings.Contains(ua, "Chrome"):
		browser = "Chrome"
	case strings.Contains(ua, "MSIE") || strings.Contains(ua, "Trident"):
		browser = "IE"
	case strings.Contains(ua, "Safari"):
		browser = "Safari"
	}
	return osName + " " + browser
}

type Page[T any] struct {
	Items    []T   `json:"items"`
	Total    int64 `json:"total"`
	Page     int   `json:"page"`
	PageSize int   `json:"page_size"`
}

const DefaultPageSize = 20
const MaxPageSize = 200

func normalizePageSize(size int) int {
	if size < 1 || size > MaxPageSize {
		return DefaultPageSize
	}
	return size
}

func scopeQuery(db *gorm.DB, table string, scope Scope) *gorm.DB {
	return db.Table(table).Where("scope_type=? AND scope_id=?", scope.Type, scope.ID)
}

func normalizeStatus(status string) string {
	if status == "disabled" {
		return status
	}
	return "active"
}

func page[T any](query *gorm.DB, columns, order string, number, size int) (Page[T], error) {
	if number < 1 {
		number = 1
	}
	size = normalizePageSize(size)
	result := Page[T]{Items: []T{}, Page: number, PageSize: size}
	if err := query.Count(&result.Total).Error; err != nil {
		return result, err
	}
	if err := query.Select(columns).Order(order).Offset((number - 1) * size).Limit(size).Scan(&result.Items).Error; err != nil {
		return result, err
	}
	return result, nil
}

func ProvisionTenant(ctx context.Context, db *gorm.DB, tenantID int64) error {
	if tenantID <= 0 {
		return ErrInput
	}
	if err := db.WithContext(ctx).Exec(`
INSERT IGNORE INTO sys_role (scope_type,scope_id,code,name,description,status)
SELECT 'tenant',?,code,name,description,status FROM sys_role WHERE scope_type='tenant' AND scope_id=0`, tenantID).Error; err != nil {
		return err
	}
	if err := db.WithContext(ctx).Exec(`
INSERT IGNORE INTO sys_menu (scope_type,scope_id,parent_id,menu_key,name,route_path,icon,permission,menu_type,sort,visible,status)
SELECT 'tenant',?,NULL,menu_key,name,route_path,icon,permission,menu_type,sort,visible,status FROM sys_menu WHERE scope_type='tenant' AND scope_id=0`, tenantID).Error; err != nil {
		return err
	}
	if err := db.WithContext(ctx).Exec(`
UPDATE sys_menu dest
 JOIN sys_menu src ON src.scope_type='tenant' AND src.scope_id=0 AND src.menu_key=dest.menu_key
 JOIN sys_menu parent ON parent.id=src.parent_id AND parent.scope_type=src.scope_type AND parent.scope_id=src.scope_id
 JOIN sys_menu dest_parent ON dest_parent.scope_type=dest.scope_type AND dest_parent.scope_id=dest.scope_id AND dest_parent.menu_key=parent.menu_key
 SET dest.parent_id=dest_parent.id WHERE dest.scope_type='tenant' AND dest.scope_id=?`, tenantID).Error; err != nil {
		return err
	}
	if err := db.WithContext(ctx).Exec(`
INSERT IGNORE INTO sys_role_menu (role_id,menu_id)
SELECT nr.id,nm.id FROM sys_role old_r
JOIN sys_menu old_m ON old_m.scope_type='tenant' AND old_m.scope_id=0
JOIN sys_role_menu old_rm ON old_rm.role_id=old_r.id AND old_rm.menu_id=old_m.id
JOIN sys_role nr ON nr.scope_type='tenant' AND nr.scope_id=? AND nr.code=old_r.code
JOIN sys_menu nm ON nm.scope_type='tenant' AND nm.scope_id=? AND nm.menu_key=old_m.menu_key
WHERE old_r.scope_type='tenant' AND old_r.scope_id=0`, tenantID, tenantID).Error; err != nil {
		return err
	}
	return nil
}

func RecordOperation(ctx context.Context, db *gorm.DB, scope Scope, principalType string, principalID int64, account, module, action, method, path, requestID string, statusCode int, duration time.Duration, success bool, message string) error {
	if !scope.Valid() {
		return ErrInput
	}
	return db.WithContext(ctx).Exec(`INSERT INTO sys_operation_log (scope_type,scope_id,principal_type,principal_id,account,module,action,method,path,request_id,status_code,duration_ms,success,message) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, scope.Type, scope.ID, principalType, principalID, account, module, action, method, path, requestID, statusCode, duration.Milliseconds(), success, message).Error
}

func RecordLogin(ctx context.Context, db *gorm.DB, scope Scope, principalType string, principalID int64, account, ip, userAgent string, success bool, message string) error {
	if !scope.Valid() {
		return ErrInput
	}
	return db.WithContext(ctx).Exec(`INSERT INTO sys_login_log (scope_type,scope_id,principal_type,principal_id,account,ip,user_agent,success,message) VALUES (?,?,?,?,?,?,?,?,?)`, scope.Type, scope.ID, principalType, principalID, account, ip, userAgent, success, message).Error
}

func ListOperationLogs(ctx context.Context, db *gorm.DB, scope Scope, search string, number, size int) (Page[OperationLog], error) {
	q := scopeQuery(db.WithContext(ctx), "sys_operation_log", scope)
	if search != "" {
		q = q.Where("account LIKE ? OR path LIKE ? OR module LIKE ?", "%"+search+"%", "%"+search+"%", "%"+search+"%")
	}
	return page[OperationLog](q, "id,principal_type,principal_id,account,module,action,method,path,status_code,duration_ms,success,message,created_at", "id DESC", number, size)
}

func ListLoginLogs(ctx context.Context, db *gorm.DB, scope Scope, search string, number, size int) (Page[LoginLog], error) {
	q := scopeQuery(db.WithContext(ctx), "sys_login_log", scope)
	if search != "" {
		q = q.Where("account LIKE ? OR ip LIKE ?", "%"+search+"%", "%"+search+"%")
	}
	return page[LoginLog](q, "id,principal_type,principal_id,account,ip,user_agent,success,message,created_at", "id DESC", number, size)
}

// ListOnlineUsers lists live sessions of every identity type. The platform
// scope sees platform admins, all tenant admins and all users; a tenant
// scope sees only its own tenant admins and users.
func ListOnlineUsers(ctx context.Context, db *gorm.DB, scope Scope, number, size int) (Page[OnlineUser], error) {
	q := db.WithContext(ctx).Table("auth_session s").
		Joins("LEFT JOIN platform_admin pa ON s.principal_type='platform_admin' AND pa.id=s.principal_id").
		Joins("LEFT JOIN tenant_admin ta ON s.principal_type='tenant_admin' AND ta.tenant_id=s.tenant_id AND ta.id=s.principal_id").
		Joins("LEFT JOIN user u ON s.principal_type='user' AND u.tenant_id=s.tenant_id AND u.id=s.principal_id").
		Joins("LEFT JOIN tenant t ON t.id=s.tenant_id").
		Where("s.revoked_at IS NULL AND s.expires_at>UTC_TIMESTAMP(6)")
	if scope.Type == "tenant" {
		q = q.Where("s.tenant_id=?", scope.ID)
	}
	result, err := page[OnlineUser](q, "s.id AS session_id,COALESCE(s.tenant_id,0) AS tenant_id,COALESCE(t.name,'') AS tenant_name,s.principal_type,s.principal_id,COALESCE(pa.account,ta.account,u.account,'') AS account,s.ip,s.user_agent,s.expires_at,s.created_at", "s.id DESC", number, size)
	if err != nil {
		return result, err
	}
	for i := range result.Items {
		result.Items[i].Device = DeviceLabel(result.Items[i].UserAgent)
	}
	return result, nil
}

func RevokeOnlineSession(ctx context.Context, db *gorm.DB, scope Scope, sessionID int64) error {
	if sessionID <= 0 || !scope.Valid() {
		return ErrInput
	}
	q := db.WithContext(ctx).Table("auth_session").Where("id=? AND revoked_at IS NULL", sessionID)
	if scope.Type == "tenant" {
		q = q.Where("tenant_id=?", scope.ID)
	}
	result := q.Update("revoked_at", gorm.Expr("UTC_TIMESTAMP(6)"))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func Monitor(ctx context.Context, db *gorm.DB, scope Scope) (map[string]any, error) {
	if !scope.Valid() {
		return nil, ErrInput
	}
	var result struct {
		Tables int64
		Users  int64
		Tasks  int64
		Logs   int64
	}
	if err := db.WithContext(ctx).Raw(`SELECT
 (SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA=DATABASE()) tables,
 (SELECT COUNT(*) FROM user) users,
 (SELECT COUNT(*) FROM ai_task) tasks,
 (SELECT COUNT(*) FROM sys_operation_log) logs`).Scan(&result).Error; err != nil {
		return nil, err
	}
	if scope.Type == "tenant" {
		result.Tables = 0
		if err := db.WithContext(ctx).Raw(`SELECT COUNT(*) FROM sys_operation_log WHERE scope_type='tenant' AND scope_id=?`, scope.ID).Scan(&result.Logs).Error; err != nil {
			return nil, err
		}
		if err := db.WithContext(ctx).Raw(`SELECT COUNT(*) FROM user WHERE tenant_id=?`, scope.ID).Scan(&result.Users).Error; err != nil {
			return nil, err
		}
		if err := db.WithContext(ctx).Raw(`SELECT COUNT(*) FROM ai_task WHERE tenant_id=?`, scope.ID).Scan(&result.Tasks).Error; err != nil {
			return nil, err
		}
	}
	return map[string]any{"tables": result.Tables, "users": result.Users, "tasks": result.Tasks, "operation_logs": result.Logs}, nil
}

func ScopeLabel(scope Scope) string {
	if scope.Type == "platform" {
		return "platform"
	}
	return fmt.Sprintf("tenant:%d", scope.ID)
}
