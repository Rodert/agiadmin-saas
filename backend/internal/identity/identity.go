package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// Session lifetimes: admins hold a sensitive console, so 24h; ordinary
// users get 7 days so the consumer app does not demand daily re-login.
// Expiry is enforced both by the JWT exp claim and the auth_session row.
const (
	AdminSessionTTL = 24 * time.Hour
	UserSessionTTL  = 7 * 24 * time.Hour
)

var ErrInvalid = errors.New("invalid credentials")
var ErrSamePassword = errors.New("new password must differ from the current password")
var ErrInput = errors.New("invalid account or password")
var ErrInvalidAccount = errors.New("account must be an email or phone number")
var ErrInvalidPassword = errors.New("password must be 8-72 characters")

type User struct {
	ID           int64  `json:"id"`
	TenantID     int64  `json:"tenant_id"`
	Account      string `json:"account"`
	PasswordHash string `json:"-"`
}

func Register(ctx context.Context, db *gorm.DB, tenantID int64, account, password string) (User, error) {
	account = strings.ToLower(strings.TrimSpace(account))
	if !(regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`).MatchString(account) || regexp.MustCompile(`^\+?[0-9]{7,15}$`).MatchString(account)) || len(account) > 100 {
		return User{}, ErrInvalidAccount
	}
	if len(password) < 8 || len(password) > 72 {
		return User{}, ErrInvalidPassword
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return User{}, err
	}
	user := User{TenantID: tenantID, Account: account, PasswordHash: string(hash)}
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Table("user").Create(&user).Error; err != nil {
			return err
		}
		grant := tx.Exec(`INSERT INTO user_membership (tenant_id,user_id,plan_id,source_type,source_no,starts_at)
 SELECT tenant_id,?,id,'register',?,UTC_TIMESTAMP(6) FROM membership_plan
 WHERE tenant_id=? AND is_default=1 AND status='active'`, user.ID, strconv.FormatInt(user.ID, 10), tenantID)
		if grant.Error != nil {
			return grant.Error
		}
		if grant.RowsAffected != 1 {
			return errors.New("active default membership plan missing")
		}
		return nil
	})
	return user, err
}

type claims struct {
	TenantID      int64  `json:"tenant_id"`
	PrincipalType string `json:"principal_type,omitempty"`
	jwt.RegisteredClaims
}

// ClientInfo is the login request origin stored on the session row so the
// online list can show each device separately.
type ClientInfo struct {
	IP        string
	UserAgent string
}

func (c ClientInfo) truncated() ClientInfo {
	clip := func(v string, n int) string {
		r := []rune(v)
		if len(r) > n {
			r = r[:n]
		}
		return string(r)
	}
	return ClientInfo{IP: clip(c.IP, 64), UserAgent: clip(c.UserAgent, 1024)}
}

func Login(ctx context.Context, db *gorm.DB, key []byte, tenantID int64, account, password string, client ClientInfo) (string, time.Time, error) {
	var user User
	err := db.WithContext(ctx).Table("user").Where("tenant_id=? AND account=? AND status='active'", tenantID, account).Take(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", time.Time{}, ErrInvalid
	}
	if err != nil {
		return "", time.Time{}, err
	}
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)) != nil {
		return "", time.Time{}, ErrInvalid
	}
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return "", time.Time{}, err
	}
	exp := time.Now().UTC().Add(UserSessionTTL)
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims{TenantID: tenantID, RegisteredClaims: jwt.RegisteredClaims{
		Issuer: "agiadmin/user", Subject: strconv.FormatInt(user.ID, 10), ID: hex.EncodeToString(nonce[:]), ExpiresAt: jwt.NewNumericDate(exp),
	}})
	raw, err := token.SignedString(key)
	if err != nil {
		return "", time.Time{}, err
	}
	digest := sha256.Sum256([]byte(raw))
	// The account may have been disabled while the password was being verified.
	client = client.truncated()
	result := db.WithContext(ctx).Exec(`INSERT INTO auth_session (tenant_id,principal_type,principal_id,token_hash,ip,user_agent,expires_at)
 SELECT tenant_id,'user',id,?,?,?,? FROM user WHERE tenant_id=? AND id=? AND status='active' AND password_hash=? FOR SHARE`, digest[:], client.IP, client.UserAgent, exp, tenantID, user.ID, user.PasswordHash)
	if result.Error != nil {
		return "", time.Time{}, result.Error
	}
	if result.RowsAffected != 1 {
		return "", time.Time{}, ErrInvalid
	}
	return raw, exp, nil
}

func Authenticate(ctx context.Context, db *gorm.DB, key []byte, tenantID int64, raw string) (User, error) {
	var c claims
	_, err := jwt.ParseWithClaims(raw, &c, func(*jwt.Token) (any, error) { return key, nil }, jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer("agiadmin/user"), jwt.WithExpirationRequired())
	if err != nil || c.TenantID != tenantID {
		return User{}, ErrInvalid
	}
	digest := sha256.Sum256([]byte(raw))
	var user User
	err = db.WithContext(ctx).Table("user u").Select("u.id,u.tenant_id,u.account").
		Joins("JOIN auth_session s ON s.tenant_id=u.tenant_id AND s.principal_type='user' AND s.principal_id=u.id").
		Where("u.tenant_id=? AND u.id=? AND u.status='active' AND s.token_hash=? AND s.revoked_at IS NULL AND s.expires_at>UTC_TIMESTAMP(6)", tenantID, c.Subject, digest[:]).Take(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return User{}, ErrInvalid
	}
	return user, err
}

func Logout(ctx context.Context, db *gorm.DB, user User, raw string) error {
	digest := sha256.Sum256([]byte(raw))
	return db.WithContext(ctx).Exec("UPDATE auth_session SET revoked_at=UTC_TIMESTAMP(6) WHERE tenant_id=? AND principal_id=? AND principal_type='user' AND token_hash=?", user.TenantID, user.ID, digest[:]).Error
}

// IssueAdminSession creates one auth_session row per admin login (per
// device/browser) and returns its bearer token. tenantID 0 is the platform
// scope and stores NULL.
func IssueAdminSession(ctx context.Context, db *gorm.DB, key []byte, tenantID int64, principalType string, principalID int64, client ClientInfo) (string, time.Time, error) {
	if principalType != "platform_admin" && principalType != "tenant_admin" {
		return "", time.Time{}, ErrInput
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", time.Time{}, err
	}
	exp := time.Now().UTC().Add(AdminSessionTTL)
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims{TenantID: tenantID, PrincipalType: principalType, RegisteredClaims: jwt.RegisteredClaims{
		Issuer: "agiadmin/admin", Subject: strconv.FormatInt(principalID, 10), ID: hex.EncodeToString(nonce[:]), ExpiresAt: jwt.NewNumericDate(exp),
	}})
	raw, err := token.SignedString(key)
	if err != nil {
		return "", time.Time{}, err
	}
	digest := sha256.Sum256([]byte(raw))
	client = client.truncated()
	var tenant any
	if tenantID > 0 {
		tenant = tenantID
	}
	err = db.WithContext(ctx).Exec(`INSERT INTO auth_session (tenant_id,principal_type,principal_id,token_hash,ip,user_agent,expires_at) VALUES (?,?,?,?,?,?,?)`,
		tenant, principalType, principalID, digest[:], client.IP, client.UserAgent, exp).Error
	if err != nil {
		return "", time.Time{}, err
	}
	return raw, exp, nil
}

// ParseAdminToken verifies signature/expiry and returns the token identity.
func ParseAdminToken(key []byte, raw string) (tenantID int64, principalType string, principalID int64, err error) {
	var c claims
	_, err = jwt.ParseWithClaims(raw, &c, func(*jwt.Token) (any, error) { return key, nil }, jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer("agiadmin/admin"), jwt.WithExpirationRequired())
	if err != nil {
		return 0, "", 0, ErrInvalid
	}
	principalID, err = strconv.ParseInt(c.Subject, 10, 64)
	if err != nil || principalID <= 0 {
		return 0, "", 0, ErrInvalid
	}
	return c.TenantID, c.PrincipalType, principalID, nil
}

// AdminSessionActive reports whether the token's session row is still live
// (not revoked by force-offline, not expired).
func AdminSessionActive(ctx context.Context, db *gorm.DB, tenantID int64, principalType string, principalID int64, raw string) (bool, error) {
	digest := sha256.Sum256([]byte(raw))
	var count int64
	q := db.WithContext(ctx).Table("auth_session").Where("token_hash=? AND principal_type=? AND principal_id=? AND revoked_at IS NULL AND expires_at>UTC_TIMESTAMP(6)", digest[:], principalType, principalID)
	if tenantID > 0 {
		q = q.Where("tenant_id=?", tenantID)
	} else {
		q = q.Where("tenant_id IS NULL")
	}
	err := q.Count(&count).Error
	return count == 1, err
}

func RevokeSessionByToken(ctx context.Context, db *gorm.DB, raw string) error {
	digest := sha256.Sum256([]byte(raw))
	return db.WithContext(ctx).Exec("UPDATE auth_session SET revoked_at=UTC_TIMESTAMP(6) WHERE token_hash=? AND revoked_at IS NULL", digest[:]).Error
}

// ChangeUserPassword verifies the current password, updates it and revokes
// every session of the user (all devices) in one transaction.
func ChangeUserPassword(ctx context.Context, db *gorm.DB, tenantID, userID int64, old, next string) error {
	if len(next) < 8 || len(next) > 72 {
		return ErrInput
	}
	if next == old {
		return ErrSamePassword
	}
	var row struct{ PasswordHash string }
	if err := db.WithContext(ctx).Table("user").Select("password_hash").
		Where("tenant_id=? AND id=? AND status='active'", tenantID, userID).Take(&row).Error; err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword([]byte(row.PasswordHash), []byte(old)) != nil {
		return ErrInvalid
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(next), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		change := tx.Table("user").Where("tenant_id=? AND id=? AND status='active' AND password_hash=?", tenantID, userID, row.PasswordHash).
			Update("password_hash", string(hash))
		if change.Error != nil {
			return change.Error
		}
		if change.RowsAffected != 1 {
			return ErrInvalid
		}
		return tx.Exec("UPDATE auth_session SET revoked_at=UTC_TIMESTAMP(6) WHERE tenant_id=? AND principal_type='user' AND principal_id=? AND revoked_at IS NULL", tenantID, userID).Error
	})
}
