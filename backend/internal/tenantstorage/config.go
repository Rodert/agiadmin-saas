package tenantstorage

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"

	"agiadmin/backend/internal/objectstorage"
	"gorm.io/gorm"
)

// Config is one tenant's stored object storage configuration plus the
// quota/usage counters sharing the tenant_storage_config row. The
// embedded objectstorage.Config carries the decrypted secret only
// when Load was given the token key; display layers must mask the
// access key and never echo the secret.
type Config struct {
	objectstorage.Config
	SecretConfigured bool
	QuotaBytes       int64
	UsedBytes        int64
	RetentionDays    int
	Found            bool
}

// Configured reports whether generated assets can be stored for this
// tenant right now. It works on a Load without decryption too: a
// stored cipher counts as a present secret.
func (c Config) Configured() bool {
	cfg := c.Config
	if cfg.SecretAccessKey == "" && c.SecretConfigured {
		cfg.SecretAccessKey = "stored"
	}
	return cfg.Configured()
}

type configRow struct {
	Provider      string
	Endpoint      string
	Bucket        string
	AccessKeyID   string
	SecretCipher  []byte
	PublicBaseURL string
	Region        string
	PathStyle     bool
	QuotaBytes    int64
	UsedBytes     int64
	RetentionDays int
}

// Load reads the tenant's storage config. A missing row is not an
// error: Found=false with quota/retention defaults. When tokenKey is
// non-empty and a secret cipher is stored, the secret is decrypted
// into the returned config; pass nil to avoid touching plaintext.
func Load(ctx context.Context, db *gorm.DB, tenantID int64, tokenKey []byte) (Config, error) {
	var row configRow
	result := db.WithContext(ctx).Raw(`SELECT provider,endpoint,bucket,access_key_id,secret_cipher,
 public_base_url,region,path_style,quota_bytes,used_bytes,retention_days
 FROM tenant_storage_config WHERE tenant_id=?`, tenantID).Scan(&row)
	if result.Error != nil {
		return Config{}, result.Error
	}
	cfg := Config{QuotaBytes: DefaultQuotaBytes, RetentionDays: DefaultRetentionDays}
	if result.RowsAffected == 0 {
		return cfg, nil
	}
	cfg.Found = true
	cfg.QuotaBytes = row.QuotaBytes
	cfg.UsedBytes = row.UsedBytes
	cfg.RetentionDays = row.RetentionDays
	cfg.SecretConfigured = len(row.SecretCipher) > 0
	cfg.Config = objectstorage.Config{
		Provider: row.Provider, Endpoint: row.Endpoint, Bucket: row.Bucket,
		AccessKeyID: row.AccessKeyID, PublicBaseURL: row.PublicBaseURL,
		Region: row.Region, PathStyle: row.PathStyle,
	}.Normalize()
	if cfg.SecretConfigured && len(tokenKey) > 0 {
		secret, err := DecryptSecret(tokenKey, row.SecretCipher)
		if err != nil {
			return Config{}, err
		}
		cfg.SecretAccessKey = secret
	}
	return cfg, nil
}

// IsConfigured is the pre-acceptance gate for image generation: the
// tenant must have a complete object storage config before any points
// are frozen, because results are stored in the tenant's own bucket.
func IsConfigured(ctx context.Context, db *gorm.DB, tenantID int64) (bool, error) {
	cfg, err := Load(ctx, db, tenantID, nil)
	if err != nil {
		return false, err
	}
	return cfg.Configured(), nil
}

// Save upserts the object storage fields plus quota/retention,
// encrypting the secret. Used bytes on the same row are left
// untouched. The caller merges "keep existing secret/access key"
// semantics before calling: Save stores exactly what it is given.
func Save(ctx context.Context, db *gorm.DB, tenantID int64, cfg objectstorage.Config, quotaBytes int64, retentionDays int, tokenKey []byte) error {
	cfg = cfg.Normalize()
	cipherText, err := EncryptSecret(tokenKey, cfg.SecretAccessKey)
	if err != nil {
		return err
	}
	return db.WithContext(ctx).Exec(`INSERT INTO tenant_storage_config
 (tenant_id,provider,endpoint,bucket,access_key_id,secret_cipher,public_base_url,region,path_style,quota_bytes,retention_days)
 VALUES (?,?,?,?,?,?,?,?,?,?,?)
 ON DUPLICATE KEY UPDATE provider=VALUES(provider),endpoint=VALUES(endpoint),bucket=VALUES(bucket),
  access_key_id=VALUES(access_key_id),secret_cipher=VALUES(secret_cipher),
  public_base_url=VALUES(public_base_url),region=VALUES(region),path_style=VALUES(path_style),
  quota_bytes=VALUES(quota_bytes),retention_days=VALUES(retention_days)`,
		tenantID, cfg.Provider, cfg.Endpoint, cfg.Bucket, cfg.AccessKeyID, cipherText,
		cfg.PublicBaseURL, cfg.Region, cfg.PathStyle, quotaBytes, retentionDays).Error
}

// Clear removes the object storage credentials, returning the tenant
// to the unconfigured state. Quota/usage counters are kept.
func Clear(ctx context.Context, db *gorm.DB, tenantID int64) error {
	return db.WithContext(ctx).Exec(`INSERT INTO tenant_storage_config (tenant_id) VALUES (?)
 ON DUPLICATE KEY UPDATE provider='',endpoint='',bucket='',access_key_id='',secret_cipher=NULL,
  public_base_url='',region='auto',path_style=0`, tenantID).Error
}

// Secret encryption reuses the redemption-code scheme: AES-256-GCM
// with key SHA-256(TOKEN_SECRET) and the nonce prefixed to the
// ciphertext, so one deployment secret protects both and rotating it
// has a single, known blast radius.
func EncryptSecret(tokenKey []byte, secret string) ([]byte, error) {
	gcm, err := secretCipher(tokenKey)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, []byte(secret), nil), nil
}

func DecryptSecret(tokenKey, data []byte) (string, error) {
	gcm, err := secretCipher(tokenKey)
	if err != nil {
		return "", err
	}
	if len(data) < gcm.NonceSize() {
		return "", errors.New("invalid storage secret cipher")
	}
	plain, err := gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], nil)
	if err != nil {
		return "", errors.New("invalid storage secret cipher")
	}
	return string(plain), nil
}

func secretCipher(tokenKey []byte) (cipher.AEAD, error) {
	if len(tokenKey) == 0 {
		return nil, errors.New("token key is required for storage secret encryption")
	}
	key := sha256.Sum256(tokenKey)
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
