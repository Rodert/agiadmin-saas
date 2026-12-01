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

type MenuItem struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Path  string `json:"path"`
	Sort  int    `json:"-"`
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

type Department struct {
	ID       int64  `json:"id,string"`
	ParentID *int64 `json:"parent_id,string,omitempty"`
	Name     string `json:"name"`
	Leader   string `json:"leader"`
	Phone    string `json:"phone"`
	Email    string `json:"email"`
	Sort     int    `json:"sort"`
	Status   string `json:"status"`
}

type DepartmentInput struct {
	ParentID *int64 `json:"parent_id"`
	Name     string `json:"name"`
	Leader   string `json:"leader"`
	Phone    string `json:"phone"`
	Email    string `json:"email"`
	Sort     int    `json:"sort"`
	Status   string `json:"status"`
}

type Post struct {
	ID     int64  `json:"id,string"`
	Code   string `json:"code"`
	Name   string `json:"name"`
	Sort   int    `json:"sort"`
	Status string `json:"status"`
}

type PostInput struct {
	Code   string `json:"code"`
	Name   string `json:"name"`
	Sort   int    `json:"sort"`
	Status string `json:"status"`
}

type DictType struct {
	ID       int64  `json:"id,string"`
	TypeCode string `json:"type_code"`
	Name     string `json:"name"`
	Remark   string `json:"remark"`
	Status   string `json:"status"`
}

type DictTypeInput struct {
	TypeCode string `json:"type_code"`
	Name     string `json:"name"`
	Remark   string `json:"remark"`
	Status   string `json:"status"`
}

type Config struct {
	ID        int64  `json:"id,string"`
	Key       string `json:"config_key"`
	Value     string `json:"config_value"`
	ValueType string `json:"value_type"`
	Remark    string `json:"remark"`
	Status    string `json:"status"`
}

type ConfigInput struct {
	Key       string `json:"config_key"`
	Value     string `json:"config_value"`
	ValueType string `json:"value_type"`
	Remark    string `json:"remark"`
	Status    string `json:"status"`
}

type Notice struct {
	ID            int64      `json:"id,string"`
	Title         string     `json:"title"`
	Content       string     `json:"content"`
	NoticeType    string     `json:"notice_type"`
	Status        string     `json:"status"`
	PublisherType string     `json:"publisher_type"`
	PublisherID   int64      `json:"publisher_id"`
	PublishAt     *time.Time `json:"publish_at,omitempty"`
}

type NoticeInput struct {
	Title      string     `json:"title"`
	Content    string     `json:"content"`
	NoticeType string     `json:"notice_type"`
	Status     string     `json:"status"`
	PublishAt  *time.Time `json:"publish_at"`
}

type Job struct {
	ID         int64      `json:"id,string"`
	Key        string     `json:"job_key"`
	Name       string     `json:"name"`
	CronExpr   string     `json:"cron_expr"`
	Handler    string     `json:"handler"`
	Status     string     `json:"status"`
	LastRunAt  *time.Time `json:"last_run_at,omitempty"`
	NextRunAt  *time.Time `json:"next_run_at,omitempty"`
	LastStatus string     `json:"last_status"`
	LastError  string     `json:"last_error"`
	ConfigJSON string     `json:"config_json"`
}

type JobInput struct {
	Key        string `json:"job_key"`
	Name       string `json:"name"`
	CronExpr   string `json:"cron_expr"`
	Handler    string `json:"handler"`
	Status     string `json:"status"`
	ConfigJSON string `json:"config_json"`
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

type OnlineUser struct {
	SessionID int64     `json:"session_id,string"`
	TenantID  int64     `json:"tenant_id,string"`
	UserID    int64     `json:"user_id,string"`
	Account   string    `json:"account"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
}

type CodegenTable struct {
	Name      string    `json:"name"`
	Comment   string    `json:"comment"`
	CreatedAt time.Time `json:"created_at"`
}

type Page[T any] struct {
	Items []T   `json:"items"`
	Total int64 `json:"total"`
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

func page[T any](query *gorm.DB, columns, order string, number int) (Page[T], error) {
	if number < 1 {
		number = 1
	}
	result := Page[T]{Items: []T{}}
	if err := query.Count(&result.Total).Error; err != nil {
		return result, err
	}
	if err := query.Select(columns).Order(order).Offset((number - 1) * 20).Limit(20).Scan(&result.Items).Error; err != nil {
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
	return db.WithContext(ctx).Exec(`
INSERT IGNORE INTO sys_job (scope_type,scope_id,job_key,name,cron_expr,handler,status,last_status,last_error,config_json)
SELECT 'tenant',?,job_key,name,cron_expr,handler,status,last_status,last_error,config_json FROM sys_job WHERE scope_type='tenant' AND scope_id=0`, tenantID).Error
}

func ListDepartments(ctx context.Context, db *gorm.DB, scope Scope, search string, number int) (Page[Department], error) {
	q := scopeQuery(db.WithContext(ctx), "sys_department", scope)
	if search != "" {
		q = q.Where("name LIKE ? OR leader LIKE ?", "%"+search+"%", "%"+search+"%")
	}
	return page[Department](q, "id,parent_id,name,leader,phone,email,sort,status", "sort,id", number)
}

func SaveDepartment(ctx context.Context, db *gorm.DB, scope Scope, id int64, in DepartmentInput) error {
	if !scope.Valid() || strings.TrimSpace(in.Name) == "" || len(in.Name) > 120 {
		return ErrInput
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Status = normalizeStatus(in.Status)
	values := []any{in.ParentID, in.Name, strings.TrimSpace(in.Leader), strings.TrimSpace(in.Phone), strings.TrimSpace(in.Email), in.Sort, in.Status}
	if id == 0 {
		return db.WithContext(ctx).Exec(`INSERT INTO sys_department (scope_type,scope_id,parent_id,name,leader,phone,email,sort,status) VALUES (?,?,?,?,?,?,?,?,?)`, append([]any{scope.Type, scope.ID}, values...)...).Error
	}
	result := db.WithContext(ctx).Exec(`UPDATE sys_department SET parent_id=?,name=?,leader=?,phone=?,email=?,sort=?,status=? WHERE id=? AND scope_type=? AND scope_id=?`, append(values, id, scope.Type, scope.ID)...)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func ListPosts(ctx context.Context, db *gorm.DB, scope Scope, search string, number int) (Page[Post], error) {
	q := scopeQuery(db.WithContext(ctx), "sys_post", scope)
	if search != "" {
		q = q.Where("code LIKE ? OR name LIKE ?", "%"+search+"%", "%"+search+"%")
	}
	return page[Post](q, "id,code,name,sort,status", "sort,id", number)
}

func SavePost(ctx context.Context, db *gorm.DB, scope Scope, id int64, in PostInput) error {
	if !scope.Valid() || !codePattern.MatchString(strings.TrimSpace(in.Code)) || strings.TrimSpace(in.Name) == "" {
		return ErrInput
	}
	in.Code, in.Name, in.Status = strings.TrimSpace(in.Code), strings.TrimSpace(in.Name), normalizeStatus(in.Status)
	if id == 0 {
		return db.WithContext(ctx).Exec(`INSERT INTO sys_post (scope_type,scope_id,code,name,sort,status) VALUES (?,?,?,?,?,?)`, scope.Type, scope.ID, in.Code, in.Name, in.Sort, in.Status).Error
	}
	result := db.WithContext(ctx).Exec(`UPDATE sys_post SET code=?,name=?,sort=?,status=? WHERE id=? AND scope_type=? AND scope_id=?`, in.Code, in.Name, in.Sort, in.Status, id, scope.Type, scope.ID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func ListDictTypes(ctx context.Context, db *gorm.DB, scope Scope, search string, number int) (Page[DictType], error) {
	q := scopeQuery(db.WithContext(ctx), "sys_dict_type", scope)
	if search != "" {
		q = q.Where("type_code LIKE ? OR name LIKE ?", "%"+search+"%", "%"+search+"%")
	}
	return page[DictType](q, "id,type_code,name,remark,status", "id DESC", number)
}

func SaveDictType(ctx context.Context, db *gorm.DB, scope Scope, id int64, in DictTypeInput) error {
	if !scope.Valid() || !codePattern.MatchString(strings.TrimSpace(in.TypeCode)) || strings.TrimSpace(in.Name) == "" {
		return ErrInput
	}
	in.TypeCode, in.Name, in.Status = strings.TrimSpace(in.TypeCode), strings.TrimSpace(in.Name), normalizeStatus(in.Status)
	if id == 0 {
		return db.WithContext(ctx).Exec(`INSERT INTO sys_dict_type (scope_type,scope_id,type_code,name,remark,status) VALUES (?,?,?,?,?,?)`, scope.Type, scope.ID, in.TypeCode, in.Name, strings.TrimSpace(in.Remark), in.Status).Error
	}
	result := db.WithContext(ctx).Exec(`UPDATE sys_dict_type SET type_code=?,name=?,remark=?,status=? WHERE id=? AND scope_type=? AND scope_id=?`, in.TypeCode, in.Name, strings.TrimSpace(in.Remark), in.Status, id, scope.Type, scope.ID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func ListConfigs(ctx context.Context, db *gorm.DB, scope Scope, search string, number int) (Page[Config], error) {
	q := scopeQuery(db.WithContext(ctx), "sys_config", scope)
	if search != "" {
		q = q.Where("config_key LIKE ? OR remark LIKE ?", "%"+search+"%", "%"+search+"%")
	}
	return page[Config](q, "id,config_key,config_value,value_type,remark,status", "id DESC", number)
}

func SaveConfig(ctx context.Context, db *gorm.DB, scope Scope, id int64, in ConfigInput) error {
	if !scope.Valid() || strings.TrimSpace(in.Key) == "" || len(in.Key) > 160 {
		return ErrInput
	}
	in.Key = strings.TrimSpace(in.Key)
	if in.ValueType == "" {
		in.ValueType = "string"
	}
	in.Status = normalizeStatus(in.Status)
	if id == 0 {
		return db.WithContext(ctx).Exec(`INSERT INTO sys_config (scope_type,scope_id,config_key,config_value,value_type,remark,status) VALUES (?,?,?,?,?,?,?)`, scope.Type, scope.ID, in.Key, in.Value, in.ValueType, strings.TrimSpace(in.Remark), in.Status).Error
	}
	result := db.WithContext(ctx).Exec(`UPDATE sys_config SET config_key=?,config_value=?,value_type=?,remark=?,status=? WHERE id=? AND scope_type=? AND scope_id=?`, in.Key, in.Value, in.ValueType, strings.TrimSpace(in.Remark), in.Status, id, scope.Type, scope.ID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func ListNotices(ctx context.Context, db *gorm.DB, scope Scope, search string, number int) (Page[Notice], error) {
	q := scopeQuery(db.WithContext(ctx), "sys_notice", scope)
	if search != "" {
		q = q.Where("title LIKE ? OR content LIKE ?", "%"+search+"%", "%"+search+"%")
	}
	return page[Notice](q, "id,title,content,notice_type,status,publisher_type,publisher_id,publish_at", "id DESC", number)
}

func SaveNotice(ctx context.Context, db *gorm.DB, scope Scope, id, publisherID int64, publisherType string, in NoticeInput) error {
	if !scope.Valid() || strings.TrimSpace(in.Title) == "" || strings.TrimSpace(in.Content) == "" {
		return ErrInput
	}
	in.Title, in.Content = strings.TrimSpace(in.Title), strings.TrimSpace(in.Content)
	if in.NoticeType == "" {
		in.NoticeType = "notice"
	}
	if in.Status == "" {
		in.Status = "draft"
	}
	if in.Status != "draft" && in.Status != "published" && in.Status != "disabled" {
		return ErrInput
	}
	if id == 0 {
		return db.WithContext(ctx).Exec(`INSERT INTO sys_notice (scope_type,scope_id,title,content,notice_type,status,publisher_type,publisher_id,publish_at) VALUES (?,?,?,?,?,?,?,?,?)`, scope.Type, scope.ID, in.Title, in.Content, in.NoticeType, in.Status, publisherType, publisherID, in.PublishAt).Error
	}
	result := db.WithContext(ctx).Exec(`UPDATE sys_notice SET title=?,content=?,notice_type=?,status=?,publish_at=?,publisher_type=?,publisher_id=? WHERE id=? AND scope_type=? AND scope_id=?`, in.Title, in.Content, in.NoticeType, in.Status, in.PublishAt, publisherType, publisherID, id, scope.Type, scope.ID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func ListJobs(ctx context.Context, db *gorm.DB, scope Scope, search string, number int) (Page[Job], error) {
	q := scopeQuery(db.WithContext(ctx), "sys_job", scope)
	if search != "" {
		q = q.Where("job_key LIKE ? OR name LIKE ?", "%"+search+"%", "%"+search+"%")
	}
	return page[Job](q, "id,job_key,name,cron_expr,handler,status,last_run_at,next_run_at,last_status,last_error,CAST(COALESCE(config_json,'{}') AS CHAR) AS config_json", "id DESC", number)
}

func SaveJob(ctx context.Context, db *gorm.DB, scope Scope, id int64, in JobInput) error {
	if !scope.Valid() || !codePattern.MatchString(strings.TrimSpace(in.Key)) || strings.TrimSpace(in.Name) == "" {
		return ErrInput
	}
	in.Key, in.Name, in.Handler = strings.TrimSpace(in.Key), strings.TrimSpace(in.Name), strings.TrimSpace(in.Handler)
	if in.Status == "" {
		in.Status = "paused"
	}
	if in.Status != "running" && in.Status != "paused" && in.Status != "disabled" {
		return ErrInput
	}
	if in.ConfigJSON == "" {
		in.ConfigJSON = "{}"
	}
	if id == 0 {
		return db.WithContext(ctx).Exec(`INSERT INTO sys_job (scope_type,scope_id,job_key,name,cron_expr,handler,status,config_json) VALUES (?,?,?,?,?,?,?,?)`, scope.Type, scope.ID, in.Key, in.Name, strings.TrimSpace(in.CronExpr), in.Handler, in.Status, in.ConfigJSON).Error
	}
	result := db.WithContext(ctx).Exec(`UPDATE sys_job SET job_key=?,name=?,cron_expr=?,handler=?,status=?,config_json=? WHERE id=? AND scope_type=? AND scope_id=?`, in.Key, in.Name, strings.TrimSpace(in.CronExpr), in.Handler, in.Status, in.ConfigJSON, id, scope.Type, scope.ID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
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

func ListOperationLogs(ctx context.Context, db *gorm.DB, scope Scope, search string, number int) (Page[OperationLog], error) {
	q := scopeQuery(db.WithContext(ctx), "sys_operation_log", scope)
	if search != "" {
		q = q.Where("account LIKE ? OR path LIKE ? OR module LIKE ?", "%"+search+"%", "%"+search+"%", "%"+search+"%")
	}
	return page[OperationLog](q, "id,principal_type,principal_id,account,module,action,method,path,status_code,duration_ms,success,message,created_at", "id DESC", number)
}

func ListLoginLogs(ctx context.Context, db *gorm.DB, scope Scope, search string, number int) (Page[LoginLog], error) {
	q := scopeQuery(db.WithContext(ctx), "sys_login_log", scope)
	if search != "" {
		q = q.Where("account LIKE ? OR ip LIKE ?", "%"+search+"%", "%"+search+"%")
	}
	return page[LoginLog](q, "id,principal_type,principal_id,account,ip,user_agent,success,message,created_at", "id DESC", number)
}

func ListOnlineUsers(ctx context.Context, db *gorm.DB, scope Scope, number int) (Page[OnlineUser], error) {
	q := db.WithContext(ctx).Table("auth_session s").Joins("JOIN user u ON u.tenant_id=s.tenant_id AND u.id=s.principal_id").
		Where("s.principal_type='user' AND s.revoked_at IS NULL AND s.expires_at>UTC_TIMESTAMP(6)")
	if scope.Type == "tenant" {
		q = q.Where("s.tenant_id=?", scope.ID)
	}
	return page[OnlineUser](q, "s.id AS session_id,s.tenant_id,s.principal_id AS user_id,u.account,s.expires_at,s.created_at", "s.id DESC", number)
}

func RevokeOnlineSession(ctx context.Context, db *gorm.DB, scope Scope, sessionID int64) error {
	if sessionID <= 0 || !scope.Valid() {
		return ErrInput
	}
	q := db.WithContext(ctx).Table("auth_session").Where("id=? AND principal_type='user' AND revoked_at IS NULL", sessionID)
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

func ListCodegenTables(ctx context.Context, db *gorm.DB) ([]CodegenTable, error) {
	var rows []CodegenTable
	err := db.WithContext(ctx).Raw(`SELECT TABLE_NAME AS name,COALESCE(TABLE_COMMENT,'') AS comment,COALESCE(CREATE_TIME,UTC_TIMESTAMP()) AS created_at FROM information_schema.TABLES WHERE TABLE_SCHEMA=DATABASE() ORDER BY TABLE_NAME`).Scan(&rows).Error
	return rows, err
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
