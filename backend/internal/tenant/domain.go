package tenant

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"regexp"
	"strings"
	"time"

	driver "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Domain kinds. A platform subdomain is generated from the tenant code and is
// active immediately; a custom domain stays pending until its TXT challenge
// is verified. Hosts are globally unique across tenants (no squatting).
const (
	DomainPlatformSubdomain = "platform_subdomain"
	DomainCustom            = "custom"
)

var (
	ErrDomainTaken      = errors.New("domain is already bound to another tenant")
	ErrDomainNotBound   = errors.New("tenant has no active domain bound")
	ErrInvalidDomain    = errors.New("invalid domain")
	ErrDomainUnverified = errors.New("domain verification failed")
)

type Domain struct {
	ID         int64      `json:"id,string"`
	TenantID   int64      `json:"tenant_id,string"`
	Kind       string     `json:"kind"`
	Host       string     `json:"host"`
	Status     string     `json:"status"`
	IsPrimary  bool       `json:"is_primary"`
	TXTRecord  string     `json:"txt_record,omitempty"`
	TXTValue   string     `json:"txt_value,omitempty"`
	VerifiedAt *time.Time `json:"verified_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

// IsLocalPlatformHost reports whether domain binding is exempt: local
// development on localhost / loopback never requires a bound domain.
func IsLocalPlatformHost(platform string) bool {
	platform = normalizeHost(platform)
	return platform == "localhost" || platform == "127.0.0.1" || platform == "::1"
}

func normalizeHost(host string) string {
	host = strings.TrimSpace(strings.ToLower(host))
	host = strings.TrimSuffix(host, ".")
	host = strings.TrimPrefix(host, "[")
	host = strings.TrimSuffix(host, "]")
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.TrimSuffix(host, ".")
}

var hostLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// NormalizeCustomHost validates a custom domain against the platform host.
// Platform subdomains must go through the platform_subdomain kind instead.
func NormalizeCustomHost(platform, host string) (string, error) {
	if strings.ContainsAny(host, ":/\\@_ ") {
		return "", ErrInvalidDomain
	}
	host = normalizeHost(host)
	platform = normalizeHost(platform)
	if len(host) < 4 || len(host) > 253 || !strings.Contains(host, ".") ||
		net.ParseIP(host) != nil || host == platform ||
		strings.HasSuffix(host, "."+platform) || host == "localhost" ||
		strings.HasSuffix(host, ".localhost") {
		return "", ErrInvalidDomain
	}
	for _, label := range strings.Split(host, ".") {
		if !hostLabel.MatchString(label) {
			return "", ErrInvalidDomain
		}
	}
	return host, nil
}

// PlatformSubdomainHost is the generated host for a tenant code.
func PlatformSubdomainHost(platform, sn string) string {
	return sn + "." + normalizeHost(platform)
}

const domainColumns = `d.id,d.tenant_id,d.kind,d.normalized_host AS host,d.status,
 (t.primary_domain_id = d.id) AS is_primary,d.verified_at,d.created_at`

func scanDomain(db *gorm.DB, where string, args ...any) (Domain, error) {
	var d Domain
	err := db.Table("tenant_domain d").Select(domainColumns).
		Joins("JOIN tenant t ON t.id=d.tenant_id").Where(where, args...).Take(&d).Error
	return d, err
}

// ListDomains returns every domain bound to a tenant, primary first.
func ListDomains(ctx context.Context, db *gorm.DB, tenantID int64) ([]Domain, error) {
	if tenantID <= 0 {
		return nil, ErrInvalidDomain
	}
	var tenantRow struct{ ID int64 }
	if err := db.WithContext(ctx).Table("tenant").Select("id").Where("id=?", tenantID).Take(&tenantRow).Error; err != nil {
		return nil, err
	}
	result := []Domain{}
	err := db.WithContext(ctx).Table("tenant_domain d").Select(domainColumns+`,
 COALESCE((SELECT v.challenge FROM domain_verification v WHERE v.tenant_id=d.tenant_id AND v.host=d.normalized_host AND v.status='pending' ORDER BY v.id DESC LIMIT 1),'') AS txt_value`).
		Joins("JOIN tenant t ON t.id=d.tenant_id").Where("d.tenant_id=?", tenantID).
		Order("is_primary DESC,d.status='active' DESC,d.id").Scan(&result).Error
	if err != nil {
		return nil, err
	}
	for i := range result {
		if result[i].Status == "pending" && result[i].TXTValue != "" {
			result[i].TXTRecord = "_agiadmin-verify." + result[i].Host
		} else {
			result[i].TXTValue = ""
		}
	}
	return result, nil
}

// BindDomain creates (or returns) a domain binding. platform_subdomain is
// generated from the tenant code and active at once; custom starts pending
// and returns the TXT challenge. A host owned by another tenant is
// ErrDomainTaken, never silently reassigned.
func BindDomain(ctx context.Context, db *gorm.DB, platform string, tenantID, actorID int64, kind, host string) (Domain, error) {
	kind = strings.TrimSpace(kind)
	host = normalizeHost(host)
	if kind == "" {
		if host == "" {
			kind = DomainPlatformSubdomain
		} else {
			kind = DomainCustom
		}
	}
	if tenantID <= 0 || (kind != DomainPlatformSubdomain && kind != DomainCustom) {
		return Domain{}, ErrInvalidDomain
	}
	var result Domain
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var tenantRow struct {
			SN              string
			PrimaryDomainID *int64
		}
		if err := tx.Table("tenant").Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("sn,primary_domain_id").Where("id=?", tenantID).Take(&tenantRow).Error; err != nil {
			return err
		}
		if kind == DomainPlatformSubdomain {
			generated := PlatformSubdomainHost(platform, tenantRow.SN)
			if host != "" && host != generated {
				return ErrInvalidDomain
			}
			host = generated
		} else {
			normalized, err := NormalizeCustomHost(platform, host)
			if err != nil {
				return err
			}
			host = normalized
		}
		var existing struct {
			ID       int64
			TenantID int64
			Kind     string
			Status   string
		}
		err := tx.Table("tenant_domain").Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id,tenant_id,kind,status").Where("normalized_host=?", host).Take(&existing).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if existing.ID != 0 && existing.TenantID != tenantID {
			return ErrDomainTaken
		}
		if existing.ID != 0 && existing.Kind != kind {
			return ErrDomainTaken
		}
		if existing.ID != 0 && existing.Status == "active" {
			result, err = scanDomain(tx, "d.id=?", existing.ID)
			return err
		}
		status := "pending"
		if kind == DomainPlatformSubdomain {
			status = "active"
		}
		if existing.ID == 0 {
			insert := tx.Exec(`INSERT INTO tenant_domain (tenant_id,kind,normalized_host,status,verified_at)
			 VALUES (?,?,?,?,IF(?='active',UTC_TIMESTAMP(6),NULL))`, tenantID, kind, host, status, status)
			if insert.Error != nil {
				var duplicate *driver.MySQLError
				if errors.As(insert.Error, &duplicate) && duplicate.Number == 1062 {
					return ErrDomainTaken
				}
				return insert.Error
			}
			if err := tx.Table("tenant_domain").Select("id").Where("normalized_host=?", host).Take(&existing.ID).Error; err != nil {
				return err
			}
		} else if kind == DomainPlatformSubdomain {
			if err := tx.Exec(`UPDATE tenant_domain SET status='active',verified_at=UTC_TIMESTAMP(6) WHERE id=?`, existing.ID).Error; err != nil {
				return err
			}
		}
		if kind == DomainCustom {
			challenge, err := newChallenge()
			if err != nil {
				return err
			}
			if err := tx.Exec(`INSERT INTO domain_verification (tenant_id,host,applicant_type,applicant_id,challenge,revision,expires_at,status)
			 VALUES (?,?,'platform_admin',?,?,1,DATE_ADD(UTC_TIMESTAMP(6),INTERVAL 7 DAY),'pending')
			 ON DUPLICATE KEY UPDATE challenge=VALUES(challenge),applicant_id=VALUES(applicant_id),expires_at=VALUES(expires_at),status='pending'`,
				tenantID, host, actorID, challenge).Error; err != nil {
				return err
			}
			result.TXTRecord = "_agiadmin-verify." + host
			result.TXTValue = challenge
		}
		if status == "active" {
			if err := ensurePrimary(tx, tenantID, existing.ID); err != nil {
				return err
			}
		}
		domain, err := scanDomain(tx, "d.id=?", existing.ID)
		if err != nil {
			return err
		}
		domain.TXTRecord, domain.TXTValue = result.TXTRecord, result.TXTValue
		result = domain
		return nil
	})
	return result, err
}

func newChallenge() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "agiadmin-verify-" + hex.EncodeToString(b[:]), nil
}

// ensurePrimary makes domainID the primary when the tenant has no active
// primary yet, and keeps tenant.access_mode in step with the primary kind.
func ensurePrimary(tx *gorm.DB, tenantID, domainID int64) error {
	var current struct {
		PrimaryDomainID *int64
		PrimaryStatus   string
	}
	err := tx.Raw(`SELECT t.primary_domain_id,COALESCE(d.status,'') AS primary_status
	 FROM tenant t LEFT JOIN tenant_domain d ON d.id=t.primary_domain_id WHERE t.id=?`, tenantID).Scan(&current).Error
	if err != nil {
		return err
	}
	if current.PrimaryDomainID != nil && current.PrimaryStatus == "active" {
		return syncAccessMode(tx, tenantID)
	}
	if err := tx.Exec(`UPDATE tenant SET primary_domain_id=? WHERE id=?`, domainID, tenantID).Error; err != nil {
		return err
	}
	return syncAccessMode(tx, tenantID)
}

func syncAccessMode(tx *gorm.DB, tenantID int64) error {
	return tx.Exec(`UPDATE tenant t LEFT JOIN tenant_domain d ON d.id=t.primary_domain_id
	 SET t.access_mode=CASE WHEN d.id IS NULL OR d.status<>'active' THEN 'path'
	   WHEN d.kind='platform_subdomain' THEN 'subdomain' ELSE 'alias' END
	 WHERE t.id=?`, tenantID).Error
}

// VerifyDomain activates a pending custom domain after its TXT challenge is
// found (or a platform admin confirms manually after an out-of-band check).
func VerifyDomain(ctx context.Context, db *gorm.DB, id int64, manualConfirm bool, lookupTXT func(string) ([]string, error)) (Domain, error) {
	if id <= 0 {
		return Domain{}, ErrInvalidDomain
	}
	if lookupTXT == nil {
		lookupTXT = net.LookupTXT
	}
	var row struct {
		TenantID  int64
		Kind      string
		Host      string
		Status    string
		Challenge string
		ExpiresAt *time.Time
	}
	err := db.WithContext(ctx).Raw(`SELECT d.tenant_id,d.kind,d.normalized_host AS host,d.status,
	 COALESCE(v.challenge,'') AS challenge,v.expires_at
	 FROM tenant_domain d LEFT JOIN domain_verification v
	   ON v.id=(SELECT MAX(v2.id) FROM domain_verification v2 WHERE v2.tenant_id=d.tenant_id AND v2.host=d.normalized_host)
	 WHERE d.id=?`, id).Scan(&row).Error
	if err != nil {
		return Domain{}, err
	}
	if row.Host == "" {
		return Domain{}, gorm.ErrRecordNotFound
	}
	if row.Status == "active" {
		return scanDomain(db.WithContext(ctx), "d.id=?", id)
	}
	if row.Kind != DomainCustom || row.Challenge == "" ||
		(row.ExpiresAt != nil && time.Now().UTC().After(*row.ExpiresAt)) {
		return Domain{}, ErrDomainUnverified
	}
	verified := manualConfirm
	if !verified {
		txts, lookupErr := lookupTXT("_agiadmin-verify." + row.Host)
		if lookupErr == nil {
			for _, txt := range txts {
				if strings.TrimSpace(txt) == row.Challenge {
					verified = true
				}
			}
		}
	}
	if !verified {
		return Domain{}, ErrDomainUnverified
	}
	var result Domain
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`UPDATE tenant_domain SET status='active',verified_at=UTC_TIMESTAMP(6) WHERE id=? AND status='pending'`, id).Error; err != nil {
			return err
		}
		if err := tx.Exec(`UPDATE domain_verification SET status='verified' WHERE tenant_id=? AND host=?`, row.TenantID, row.Host).Error; err != nil {
			return err
		}
		if err := ensurePrimary(tx, row.TenantID, id); err != nil {
			return err
		}
		var err error
		result, err = scanDomain(tx, "d.id=?", id)
		return err
	})
	return result, err
}

// DeleteDomain removes a binding and reassigns the primary domain to another
// active domain when one exists.
func DeleteDomain(ctx context.Context, db *gorm.DB, id int64) error {
	if id <= 0 {
		return ErrInvalidDomain
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row struct {
			TenantID int64
			Host     string
		}
		if err := tx.Table("tenant_domain").Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("tenant_id,normalized_host AS host").Where("id=?", id).Take(&row).Error; err != nil {
			return err
		}
		// Clear/reassign primary first: tenant.primary_domain_id references it.
		var next *int64
		var candidate struct{ ID int64 }
		err := tx.Table("tenant_domain").Select("id").
			Where("tenant_id=? AND id<>? AND status='active'", row.TenantID, id).Order("id").Take(&candidate).Error
		if err == nil {
			next = &candidate.ID
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := tx.Exec(`UPDATE tenant SET primary_domain_id=? WHERE id=? AND primary_domain_id=?`, next, row.TenantID, id).Error; err != nil {
			return err
		}
		if err := tx.Exec(`DELETE FROM domain_verification WHERE tenant_id=? AND host=?`, row.TenantID, row.Host).Error; err != nil {
			return err
		}
		if err := tx.Exec(`DELETE FROM tenant_domain WHERE id=?`, id).Error; err != nil {
			return err
		}
		return syncAccessMode(tx, row.TenantID)
	})
}
