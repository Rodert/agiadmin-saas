// Package admin provides the scoped queries and account operations for the two consoles.
package admin

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"agiadmin/backend/internal/identity"
	"agiadmin/backend/internal/system"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const DefaultPageSize = 20
const MaxPageSize = 200

func normalizePageSize(size int) int {
	if size < 1 || size > MaxPageSize {
		return DefaultPageSize
	}
	return size
}

type Overview struct {
	Tenants int64 `json:"tenants"`
	Users   int64 `json:"users"`
	Tasks   int64 `json:"tasks"`
	Admins  int64 `json:"admins"`
}

func Dashboard(ctx context.Context, db *gorm.DB, site int64) (Overview, error) {
	var result Overview
	q := db.WithContext(ctx)
	if site == 0 {
		err := q.Raw(`SELECT (SELECT COUNT(*) FROM tenant) tenants,(SELECT COUNT(*) FROM user) users,
   (SELECT COUNT(*) FROM ai_task) tasks,(SELECT COUNT(*) FROM platform_admin) admins`).Scan(&result).Error
		return result, err
	}
	err := q.Raw(`SELECT (SELECT COUNT(*) FROM user WHERE tenant_id=?) users,(SELECT COUNT(*) FROM ai_task WHERE tenant_id=?) tasks,
 (SELECT COUNT(*) FROM tenant_admin WHERE tenant_id=?) admins`, site, site, site).Scan(&result).Error
	return result, err
}

type TenantRow struct {
	ID           int64  `json:"id,string"`
	SN           string `json:"sn"`
	Name         string `json:"name"`
	Status       string `json:"status"`
	Granted      bool   `json:"image_granted"`
	DomainStatus string `json:"domain_status"` // active | pending | unbound
	PrimaryHost  string `json:"primary_host"`  // "" when no active domain is bound
}
type AccountRow struct {
	ID        int64  `json:"id,string"`
	Account   string `json:"account"`
	Role      string `json:"role,omitempty"`
	Status    string `json:"status"`
	Available string `json:"available_points,omitempty"`
	Frozen    string `json:"frozen_points,omitempty"`
}

type Page[T any] struct {
	Items    []T   `json:"items"`
	Total    int64 `json:"total"`
	Page     int   `json:"page"`
	PageSize int   `json:"page_size"`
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
	err := query.Select(columns).Order(order).Offset((number - 1) * size).Limit(size).Scan(&result.Items).Error
	return result, err
}

func Tenants(ctx context.Context, db *gorm.DB, search string, number, size int) (Page[TenantRow], error) {
	q := db.WithContext(ctx).Table("tenant t").Joins("LEFT JOIN tenant_app a ON a.tenant_id=t.id AND a.app_code='image'")
	if search != "" {
		q = q.Where("INSTR(t.sn,?)>0 OR INSTR(t.name,?)>0", search, search)
	}
	return page[TenantRow](q, `t.id,t.sn,t.name,t.status,COALESCE(a.granted,0) AS granted,
 CASE WHEN EXISTS (SELECT 1 FROM tenant_domain d WHERE d.tenant_id=t.id AND d.status='active') THEN 'active'
      WHEN EXISTS (SELECT 1 FROM tenant_domain d WHERE d.tenant_id=t.id AND d.status='pending') THEN 'pending'
      ELSE 'unbound' END AS domain_status,
 COALESCE((SELECT d.normalized_host FROM tenant_domain d WHERE d.id=t.primary_domain_id AND d.status='active'),
          (SELECT d.normalized_host FROM tenant_domain d WHERE d.tenant_id=t.id AND d.status='active' ORDER BY d.id LIMIT 1),
          '') AS primary_host`, "t.id DESC", number, size)
}

func administrators(db *gorm.DB, site int64) *gorm.DB {
	if site == 0 {
		return db.Table("platform_admin")
	}
	return db.Table("tenant_admin").Where("tenant_id=?", site)
}

func Accounts(ctx context.Context, db *gorm.DB, site int64, admins bool, search string, number, size int) (Page[AccountRow], error) {
	q := db.WithContext(ctx)
	columns := "id,account,status,role"
	if admins {
		q = administrators(q, site)
	} else {
		if site == 0 {
			return Page[AccountRow]{}, identity.ErrInput
		}
		q = q.Table("user").Where("tenant_id=?", site)
		columns = "id,account,status,available_points AS available,frozen_points AS frozen"
	}
	if search != "" {
		q = q.Where("INSTR(account,?)>0", search)
	}
	return page[AccountRow](q, columns, "id DESC", number, size)
}

func AddAdmin(ctx context.Context, db *gorm.DB, site int64, account, password, role string, access system.Access) error {
	account = strings.TrimSpace(account)
	role = strings.TrimSpace(role)
	if account == "" || strings.Contains(account, ":") || len(account) > 100 || len(password) < 8 || len(password) > 72 || !system.ValidCode(role) {
		return identity.ErrInput
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	values := map[string]any{"account": account, "password_hash": string(hash), "must_change_password": true, "role": role}
	if site != 0 {
		values["tenant_id"] = site
	}
	tx := db.WithContext(ctx).Begin()
	if tx.Error != nil {
		return tx.Error
	}
	if err := administrators(tx, site).Create(values).Error; err != nil {
		tx.Rollback()
		return err
	}
	var row struct{ ID int64 }
	if err := administrators(tx, site).Select("id").Where("account=?", account).Take(&row).Error; err != nil {
		tx.Rollback()
		return err
	}
	scope, adminType := adminScope(site)
	if err := system.CheckAssignableRole(ctx, tx, scope, access, role); err != nil {
		tx.Rollback()
		return err
	}
	if err := system.BindAdminRole(ctx, tx, scope, adminType, row.ID, role); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit().Error
}

func adminScope(site int64) (system.Scope, string) {
	if site == 0 {
		return system.PlatformScope(), "platform_admin"
	}
	return system.TenantScope(site), "tenant_admin"
}

func ChangeRole(ctx context.Context, db *gorm.DB, site, actor, target int64, code string, access system.Access) error {
	if actor == target {
		return ErrSelf
	}
	if !system.ValidCode(code) {
		return identity.ErrInput
	}
	scope, kind := adminScope(site)
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockAdminTarget(tx, site, actor, target); err != nil {
			return err
		}
		if err := system.CheckAssignableRole(ctx, tx, scope, access, code); err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM sys_admin_role WHERE scope_type=? AND scope_id=? AND admin_type=? AND admin_id=?", scope.Type, scope.ID, kind, target).Error; err != nil {
			return err
		}
		if err := system.BindAdminRole(ctx, tx, scope, kind, target, code); err != nil {
			return err
		}
		return administrators(tx, site).Where("id=?", target).Update("role", code).Error
	})
}

// Lock both accounts in the same order. Only an active owner may change another owner.
func lockAdminTarget(tx *gorm.DB, site, actor, target int64) error {
	var rows []AccountRow
	if err := administrators(tx, site).Select("id,status").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id IN ?", []int64{actor, target}).Order("id").Find(&rows).Error; err != nil {
		return err
	}
	actorActive, found := false, false
	for _, row := range rows {
		if row.ID == actor {
			actorActive = row.Status == "active"
		}
		if row.ID == target {
			found = true
		}
	}
	if !actorActive {
		return identity.ErrInvalid
	}
	if !found {
		return gorm.ErrRecordNotFound
	}
	scope, kind := adminScope(site)
	var owners []int64
	err := tx.Table("sys_admin_role a").Joins("JOIN sys_role r ON r.id=a.role_id AND r.scope_type=a.scope_type AND r.scope_id=a.scope_id").
		Where("a.scope_type=? AND a.scope_id=? AND a.admin_type=? AND a.admin_id IN ? AND r.code='owner' AND r.status='active'", scope.Type, scope.ID, kind, []int64{actor, target}).Pluck("a.admin_id", &owners).Error
	if err != nil {
		return err
	}
	if slices.Contains(owners, target) && !slices.Contains(owners, actor) {
		return system.ErrForbidden
	}
	return nil
}

func validStatus(s string) bool { return s == "active" || s == "disabled" }

var ErrSelf = errors.New("cannot disable the current administrator")

func SetAdminStatus(ctx context.Context, db *gorm.DB, site, actor, target int64, status string) error {
	if !validStatus(status) {
		return identity.ErrInput
	}
	if actor == target && status == "disabled" {
		return ErrSelf
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockAdminTarget(tx, site, actor, target); err != nil {
			return err
		}
		return administrators(tx, site).Where("id=?", target).Update("status", status).Error
	})
}

func SetUserStatus(ctx context.Context, db *gorm.DB, site, target int64, status string) error {
	if site == 0 || !validStatus(status) {
		return identity.ErrInput
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row struct{ ID int64 }
		if err := tx.Table("user").Where("tenant_id=? AND id=?", site, target).Clauses(clause.Locking{Strength: "UPDATE"}).Take(&row).Error; err != nil {
			return err
		}
		if err := tx.Table("user").Where("tenant_id=? AND id=?", site, target).Update("status", status).Error; err != nil {
			return err
		}
		if status == "disabled" {
			return tx.Exec("UPDATE auth_session SET revoked_at=UTC_TIMESTAMP(6) WHERE tenant_id=? AND principal_type='user' AND principal_id=? AND revoked_at IS NULL", site, target).Error
		}
		return nil
	})
}

func SetTenantStatus(ctx context.Context, db *gorm.DB, id int64, status string) error {
	if !validStatus(status) {
		return identity.ErrInput
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row struct{ ID int64 }
		if err := tx.Table("tenant").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=?", id).Take(&row).Error; err != nil {
			return err
		}
		return tx.Table("tenant").Where("id=?", id).Update("status", status).Error
	})
}

type Brand struct {
	Name    string `json:"name"`
	Contact string `json:"contact"`
}

func SiteBrand(ctx context.Context, db *gorm.DB, site int64) (Brand, error) {
	var b Brand
	err := db.WithContext(ctx).Table("tenant_brand").Select("site_name AS name,COALESCE(contact,'') AS contact").Where("tenant_id=?", site).Take(&b).Error
	return b, err
}
func SaveBrand(ctx context.Context, db *gorm.DB, site int64, b Brand) error {
	b.Name = strings.TrimSpace(b.Name)
	b.Contact = strings.TrimSpace(b.Contact)
	if b.Name == "" || utf8.RuneCountInString(b.Name) > 120 || utf8.RuneCountInString(b.Contact) > 160 {
		return identity.ErrInput
	}
	return db.WithContext(ctx).Table("tenant_brand").Where("tenant_id=?", site).Updates(map[string]any{"site_name": b.Name, "contact": b.Contact}).Error
}

var ErrSamePassword = errors.New("new password must differ from the current password")

func ChangePassword(ctx context.Context, db *gorm.DB, site, id int64, old, next string) error {
	if len(next) < 8 || len(next) > 72 {
		return identity.ErrInput
	}
	if next == old {
		return ErrSamePassword
	}
	var row struct{ PasswordHash string }
	q := func() *gorm.DB {
		return administrators(db.WithContext(ctx), site).Where("id=? AND status='active'", id)
	}
	if err := q().Select("password_hash").Take(&row).Error; err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword([]byte(row.PasswordHash), []byte(old)) != nil {
		return identity.ErrInvalid
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(next), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	// Password update and revoking every existing session of this admin
	// happen in one transaction, scoped to exactly this admin identity:
	// a tenant admin change must never revoke a platform admin session
	// that happens to share the numeric id (and vice versa).
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		change := administrators(tx, site).Where("id=? AND status='active' AND password_hash=?", id, row.PasswordHash).
			Updates(map[string]any{"password_hash": string(hash), "must_change_password": false})
		if change.Error != nil {
			return change.Error
		}
		if change.RowsAffected != 1 {
			return identity.ErrInvalid
		}
		if site > 0 {
			return tx.Exec("UPDATE auth_session SET revoked_at=UTC_TIMESTAMP(6) WHERE tenant_id=? AND principal_type='tenant_admin' AND principal_id=? AND revoked_at IS NULL", site, id).Error
		}
		return tx.Exec("UPDATE auth_session SET revoked_at=UTC_TIMESTAMP(6) WHERE tenant_id IS NULL AND principal_type='platform_admin' AND principal_id=? AND revoked_at IS NULL", id).Error
	})
}
