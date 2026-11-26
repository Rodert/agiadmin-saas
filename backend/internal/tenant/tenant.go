package tenant

import (
	"context"
	"errors"
	"net"
	"regexp"
	"strconv"
	"strings"

	driver "github.com/go-sql-driver/mysql"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

type Site struct {
	ID   int64  `json:"id"`
	SN   string `json:"sn"`
	Name string `json:"name"`
}

var ErrDetails = errors.New("invalid site code, site name, administrator or password (8–72 bytes)")
var ErrAssigned = errors.New("site code is already assigned, check the original provisioning details")

var slug = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

// Create provisions a site, its root administrator and its free plan atomically.
func Create(ctx context.Context, db *gorm.DB, sn, name, account, password string) (Site, error) {
	site := Site{SN: sn, Name: name}
	if !slug.MatchString(sn) || strings.TrimSpace(name) == "" || len(name) > 120 || strings.TrimSpace(account) == "" || len(account) > 100 || len(password) < 8 || len(password) > 72 {
		return Site{}, ErrDetails
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return Site{}, err
	}
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// A repeated command must never reset the existing administrator's password.
		if err := tx.Table("tenant").Create(&site).Error; err != nil {
			var duplicate *driver.MySQLError
			if !errors.As(err, &duplicate) || duplicate.Number != 1062 {
				return err
			}
			var existing struct {
				Site
				PasswordHash string
			}
			err = tx.Table("tenant t").Select("t.id,t.sn,t.name,a.password_hash").
				Joins("JOIN tenant_admin a ON a.tenant_id=t.id").
				Where("t.sn=? AND t.name=? AND a.account=? AND a.role='owner'", sn, name, account).
				Take(&existing).Error
			if err != nil || bcrypt.CompareHashAndPassword([]byte(existing.PasswordHash), []byte(password)) != nil {
				return ErrAssigned
			}
			site = existing.Site
			return nil
		}
		if err := tx.Exec("INSERT INTO tenant_brand (tenant_id,site_name) VALUES (?,?)", site.ID, name).Error; err != nil {
			return err
		}
		if err := tx.Exec("INSERT INTO tenant_admin (tenant_id,account,password_hash,role) VALUES (?,?,?,'owner')", site.ID, account, string(hash)).Error; err != nil {
			return err
		}
		if err := tx.Exec("INSERT INTO membership_plan (tenant_id,plan_code,name,is_default) VALUES (?,'free','免费会员',1)", site.ID).Error; err != nil {
			return err
		}
		if err := tx.Exec("INSERT INTO distribution_config (tenant_id) VALUES (?)", site.ID).Error; err != nil {
			return err
		}
		return tx.Exec("INSERT INTO tenant_settlement_account (tenant_id) VALUES (?)", site.ID).Error
	})
	return site, err
}

// Resolve checks host ownership before the HTTP layer dispatches a tenant route.
func Resolve(ctx context.Context, db *gorm.DB, platform, host, path string) (Site, string, error) {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	query := db.WithContext(ctx).Table("tenant t").Select("t.id,t.sn,b.site_name AS name").
		Joins("JOIN tenant_brand b ON b.tenant_id=t.id").
		Where("t.status='active' AND (t.contract_expires_at IS NULL OR t.contract_expires_at > UTC_TIMESTAMP(6))")
	suffix := "." + platform
	switch {
	case host == platform:
		if !strings.HasPrefix(path, "/t/") {
			return Site{}, "", gorm.ErrRecordNotFound
		}
		value, rest, ok := strings.Cut(strings.TrimPrefix(path, "/t/"), "/")
		id, err := strconv.ParseInt(value, 10, 64)
		if !ok || err != nil || id <= 0 {
			return Site{}, "", gorm.ErrRecordNotFound
		}
		query = query.Where("t.id=?", id)
		path = "/" + rest
	case strings.HasSuffix(host, suffix):
		code := strings.TrimSuffix(host, suffix)
		if !slug.MatchString(code) {
			return Site{}, "", gorm.ErrRecordNotFound
		}
		query = query.Where("t.sn=?", code)
	default:
		query = query.Joins("JOIN tenant_domain d ON d.tenant_id=t.id").Where("d.normalized_host=? AND d.status='active' AND d.verified_at IS NOT NULL", host)
	}
	var site Site
	err := query.Take(&site).Error
	return site, path, err
}
