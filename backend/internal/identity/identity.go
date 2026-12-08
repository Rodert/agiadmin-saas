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

var ErrInvalid = errors.New("invalid credentials")
var ErrInput = errors.New("invalid account or password")

type User struct {
	ID           int64  `json:"id"`
	TenantID     int64  `json:"tenant_id"`
	Account      string `json:"account"`
	PasswordHash string `json:"-"`
}

func Register(ctx context.Context, db *gorm.DB, tenantID int64, account, password string) (User, error) {
	account = strings.ToLower(strings.TrimSpace(account))
	if !(regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`).MatchString(account) || regexp.MustCompile(`^\+?[0-9]{7,15}$`).MatchString(account)) || len(account) > 100 || len(password) < 8 || len(password) > 72 {
		return User{}, ErrInput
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
	TenantID int64 `json:"tenant_id"`
	jwt.RegisteredClaims
}

func Login(ctx context.Context, db *gorm.DB, key []byte, tenantID int64, account, password string) (string, error) {
	var user User
	err := db.WithContext(ctx).Table("user").Where("tenant_id=? AND account=? AND status='active'", tenantID, account).Take(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", ErrInvalid
	}
	if err != nil {
		return "", err
	}
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)) != nil {
		return "", ErrInvalid
	}
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return "", err
	}
	exp := time.Now().UTC().Add(24 * time.Hour)
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims{TenantID: tenantID, RegisteredClaims: jwt.RegisteredClaims{
		Issuer: "agiadmin/user", Subject: strconv.FormatInt(user.ID, 10), ID: hex.EncodeToString(nonce[:]), ExpiresAt: jwt.NewNumericDate(exp),
	}})
	raw, err := token.SignedString(key)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256([]byte(raw))
	// The account may have been disabled while the password was being verified.
	result := db.WithContext(ctx).Exec(`INSERT INTO auth_session (tenant_id,principal_type,principal_id,token_hash,expires_at)
 SELECT tenant_id,'user',id,?,? FROM user WHERE tenant_id=? AND id=? AND status='active' AND password_hash=? FOR SHARE`, digest[:], exp, tenantID, user.ID, user.PasswordHash)
	if result.Error != nil {
		return "", result.Error
	}
	if result.RowsAffected != 1 {
		return "", ErrInvalid
	}
	return raw, nil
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
