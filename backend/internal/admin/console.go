// Package admin provides the scoped queries and account operations for the two consoles.
package admin

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"agiadmin/backend/internal/identity"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const PageSize = 20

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
	ID      int64  `json:"id,string"`
	SN      string `json:"sn"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Granted bool   `json:"image_granted"`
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
	Items []T   `json:"items"`
	Total int64 `json:"total"`
}

func page[T any](query *gorm.DB, columns, order string, number int) (Page[T], error) {
	result := Page[T]{Items: []T{}}
	if err := query.Count(&result.Total).Error; err != nil {
		return result, err
	}
	err := query.Select(columns).Order(order).Offset((number - 1) * PageSize).Limit(PageSize).Scan(&result.Items).Error
	return result, err
}

func Tenants(ctx context.Context, db *gorm.DB, search string, number int) (Page[TenantRow], error) {
	q := db.WithContext(ctx).Table("tenant t").Joins("LEFT JOIN tenant_app a ON a.tenant_id=t.id AND a.app_code='image'")
	if search != "" {
		q = q.Where("INSTR(t.sn,?)>0 OR INSTR(t.name,?)>0", search, search)
	}
	return page[TenantRow](q, "t.id,t.sn,t.name,t.status,COALESCE(a.granted,0) AS granted", "t.id DESC", number)
}

func administrators(db *gorm.DB, site int64) *gorm.DB {
	if site == 0 {
		return db.Table("platform_admin")
	}
	return db.Table("tenant_admin").Where("tenant_id=?", site)
}

func Accounts(ctx context.Context, db *gorm.DB, site int64, admins bool, search string, number int) (Page[AccountRow], error) {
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
	return page[AccountRow](q, columns, "id DESC", number)
}

func AddAdmin(ctx context.Context, db *gorm.DB, site int64, account, password, role string) error {
	account = strings.TrimSpace(account)
	if account == "" || strings.Contains(account, ":") || len(account) > 100 || len(password) < 8 || len(password) > 72 || (role != "owner" && role != "viewer") {
		return identity.ErrInput
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	values := map[string]any{"account": account, "password_hash": string(hash), "role": role}
	if site != 0 {
		values["tenant_id"] = site
	}
	return administrators(db.WithContext(ctx), site).Create(values).Error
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
		// Lock both in ID order so simultaneous actions cannot disable every owner.
		var rows []AccountRow
		err := administrators(tx, site).Select("id,status,role").Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id IN ?", []int64{actor, target}).Order("id").Find(&rows).Error
		if err != nil {
			return err
		}
		var activeActor, found bool
		for _, r := range rows {
			if r.ID == actor {
				activeActor = r.Role == "owner" && r.Status == "active"
			}
			if r.ID == target {
				found = true
			}
		}
		if !activeActor {
			return identity.ErrInvalid
		}
		if !found {
			return gorm.ErrRecordNotFound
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

func ChangePassword(ctx context.Context, db *gorm.DB, site, id int64, old, next string) error {
	if len(next) < 8 || len(next) > 72 {
		return identity.ErrInput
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
	change := q().Where("password_hash=?", row.PasswordHash).Update("password_hash", string(hash))
	if change.Error != nil {
		return change.Error
	}
	if change.RowsAffected != 1 {
		return identity.ErrInvalid
	}
	return nil
}
