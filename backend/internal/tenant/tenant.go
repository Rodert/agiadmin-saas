package tenant

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"agiadmin/backend/internal/system"
	driver "github.com/go-sql-driver/mysql"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

type Site struct {
	ID           int64  `json:"id"`
	SN           string `json:"sn"`
	Name         string `json:"name"`
	LogoKey      string `json:"logo_key,omitempty"`
	Contact      string `json:"contact,omitempty"`
	ThemeColor   string `json:"theme_color,omitempty"`
	Announcement string `json:"announcement,omitempty"`
}

var ErrDetails = errors.New("invalid site code, site name, administrator or password (8–72 bytes)")
var ErrAssigned = errors.New("site code is already assigned, check the original provisioning details")

var slug = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

// IsPlatformHost accepts the configured host and the loopback aliases used by
// local Docker debugging when the configured host is localhost.
func IsPlatformHost(platform, host string) bool {
	platform = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(platform)), ".")
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if host == platform {
		return true
	}
	return platform == "localhost" && (host == "127.0.0.1" || host == "::1")
}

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
	// Tenant provisioning copies several scoped permission rows. A dedicated
	// READ COMMITTED transaction avoids retaining repeatable-read gap locks
	// across those INSERT ... SELECT statements when two sites are opened at
	// the same time.
	tx := db.WithContext(ctx).Begin(&sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if tx.Error != nil {
		return Site{}, tx.Error
	}
	err = func() error {
		// A repeated command must never reset the existing administrator's password.
		row := map[string]any{"sn": sn, "name": name}
		if err := tx.Table("tenant").Create(row).Error; err != nil {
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
				Joins("JOIN sys_admin_role ar ON ar.scope_type='tenant' AND ar.scope_id=t.id AND ar.admin_type='tenant_admin' AND ar.admin_id=a.id").
				Joins("JOIN sys_role r ON r.id=ar.role_id AND r.scope_type=ar.scope_type AND r.scope_id=ar.scope_id AND r.code='owner' AND r.status='active'").
				Where("t.sn=? AND t.name=? AND a.account=? AND a.status='active'", sn, name, account).
				Take(&existing).Error
			if err != nil || bcrypt.CompareHashAndPassword([]byte(existing.PasswordHash), []byte(password)) != nil {
				return ErrAssigned
			}
			site = existing.Site
			return nil
		}
		if err := tx.Table("tenant").Select("id").Where("sn=?", sn).Scan(&site.ID).Error; err != nil {
			return err
		}
		if err := tx.Exec("INSERT INTO tenant_brand (tenant_id,site_name) VALUES (?,?)", site.ID, name).Error; err != nil {
			return err
		}
		if err := tx.Exec("INSERT INTO tenant_admin (tenant_id,account,password_hash,must_change_password,role) VALUES (?,?,?,1,'owner')", site.ID, account, string(hash)).Error; err != nil {
			return err
		}
		if err := tx.Exec("INSERT INTO membership_plan (tenant_id,plan_code,name,is_default) VALUES (?,'free','免费会员',1)", site.ID).Error; err != nil {
			return err
		}
		// App rows for task FKs: chat is on by default, image needs a grant.
		if err := tx.Exec("INSERT INTO tenant_app (tenant_id,app_code,granted,enabled) VALUES (?,'chat',1,1),(?,'image',0,0)", site.ID, site.ID).Error; err != nil {
			return err
		}
		// Chat is granted by default, so the free plan must include it or
		// registered users cannot chat out of the box.
		if err := tx.Exec(`INSERT INTO membership_plan_app (tenant_id,plan_id,app_code,entitlement)
		 SELECT tenant_id,id,'chat',JSON_OBJECT() FROM membership_plan WHERE tenant_id=? AND is_default=1`, site.ID).Error; err != nil {
			return err
		}
		if err := tx.Exec("INSERT INTO distribution_config (tenant_id) VALUES (?)", site.ID).Error; err != nil {
			return err
		}
		if err := tx.Exec("INSERT INTO tenant_settlement_account (tenant_id) VALUES (?)", site.ID).Error; err != nil {
			return err
		}
		if err := system.ProvisionTenant(ctx, tx, site.ID); err != nil {
			return err
		}
		var ownerID int64
		if err := tx.Table("tenant_admin").Select("id").Where("tenant_id=? AND account=?", site.ID, account).Take(&ownerID).Error; err != nil {
			return err
		}
		return system.BindAdminRole(ctx, tx, system.TenantScope(site.ID), "tenant_admin", ownerID, "owner")
	}()
	if err != nil {
		tx.Rollback()
		return Site{}, err
	}
	if err := tx.Commit().Error; err != nil {
		return Site{}, err
	}
	return site, err
}

// Resolve checks host ownership before the HTTP layer dispatches a tenant route.
//
// Domain binding is mandatory outside local development: when the platform
// host is not localhost/loopback, a tenant site (including the demo tenant
// and the /t/{id} path form) only opens when the tenant has an active bound
// domain, and a subdomain/custom host only opens for its bound tenant.
func Resolve(ctx context.Context, db *gorm.DB, platform, host, path string) (Site, string, error) {
	host = normalizeHost(host)
	platform = normalizeHost(platform)
	local := IsLocalPlatformHost(platform)
	query := db.WithContext(ctx).Table("tenant t").Select("t.id,t.sn,b.site_name AS name,COALESCE(b.logo_key,'') AS logo_key,COALESCE(b.contact,'') AS contact,b.theme_color,b.announcement").
		Joins("JOIN tenant_brand b ON b.tenant_id=t.id").
		Where("t.status='active' AND (t.contract_expires_at IS NULL OR t.contract_expires_at > UTC_TIMESTAMP(6))")
	suffix := "." + platform
	switch {
	case IsPlatformHost(platform, host):
		if !strings.HasPrefix(path, "/t/") {
			return Site{}, "", gorm.ErrRecordNotFound
		}
		value, rest, ok := strings.Cut(strings.TrimPrefix(path, "/t/"), "/")
		id, err := strconv.ParseInt(value, 10, 64)
		if !ok || err != nil || id <= 0 {
			return Site{}, "", gorm.ErrRecordNotFound
		}
		query = query.Where("t.id=?", id)
		if !local {
			query = query.Where(`EXISTS (SELECT 1 FROM tenant_domain d
			 WHERE d.tenant_id=t.id AND d.status='active' AND d.verified_at IS NOT NULL)`)
		}
		path = "/" + rest
	case strings.HasSuffix(host, suffix):
		code := strings.TrimSuffix(host, suffix)
		if !slug.MatchString(code) {
			return Site{}, "", gorm.ErrRecordNotFound
		}
		if local {
			query = query.Where("t.sn=?", code)
		} else {
			// The bound platform_subdomain record decides ownership, so an
			// unbound tenant code never opens on the platform suffix.
			query = query.Joins("JOIN tenant_domain d ON d.tenant_id=t.id").
				Where("d.normalized_host=? AND d.kind='platform_subdomain' AND d.status='active' AND d.verified_at IS NOT NULL", host)
		}
	default:
		query = query.Joins("JOIN tenant_domain d ON d.tenant_id=t.id").
			Where("d.normalized_host=? AND d.kind='custom' AND d.status='active' AND d.verified_at IS NOT NULL", host)
	}
	var site Site
	err := query.Take(&site).Error
	if errors.Is(err, gorm.ErrRecordNotFound) && !local {
		// Distinguish "site exists but domain not bound" for a clear error.
		return Site{}, "", ErrDomainNotBound
	}
	return site, path, err
}
