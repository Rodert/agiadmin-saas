// Package assetstore provides the unified object-storage abstraction for
// tenant assets (generated images, uploads and similar blobs).
//
// All objects live in one platform bucket / directory and are isolated by
// key prefix: tenants/{tenantID}/{category}/... . Callers should prefer
// TenantStore, which builds and enforces that prefix, over using raw keys.
// Tenant identity must come from the authenticated entry point / token,
// never from a client-supplied tenant_id (see docs/design-lock-checklist.md).
//
// Two implementations are provided: LocalStore for development and
// S3Store for S3-compatible object storage (including OSS-style endpoints).
package assetstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

var (
	ErrNotFound         = errors.New("assetstore: object not found")
	ErrInvalidKey       = errors.New("assetstore: invalid key")
	ErrInvalidTenant    = errors.New("assetstore: invalid tenant")
	ErrInvalidConfig    = errors.New("assetstore: invalid config")
	ErrInvalidMetadata  = errors.New("assetstore: invalid metadata")
	ErrSizeMismatch     = errors.New("assetstore: size mismatch")
	ErrQuotaExceeded    = errors.New("assetstore: quota exceeded")
	ErrInvalidRetention = errors.New("assetstore: invalid retention policy")
)

// MaxKeyBytes is the S3 object-key limit; local storage follows it too so a
// key accepted in development stays valid in production.
const MaxKeyBytes = 1024

// DefaultListLimit caps one List page when the caller does not set a limit.
const DefaultListLimit = 1000

// Object describes one stored asset. ETag is opaque and implementation
// specific; do not parse it.
type Object struct {
	Key         string
	Size        int64
	ContentType string
	ETag        string
	ModifiedAt  time.Time
	Metadata    map[string]string
}

// PutOptions carries optional object attributes. Size is the expected byte
// length, or -1 when unknown. When Size >= 0 implementations verify it.
type PutOptions struct {
	ContentType string
	Size        int64
	Metadata    map[string]string
}

// ListOptions pages through List results in ascending key order.
// ContinuationToken is the opaque NextToken of the previous page.
type ListOptions struct {
	Limit             int
	ContinuationToken string
}

type ListResult struct {
	Objects   []Object
	NextToken string
	Truncated bool
}

// Store is the unified OSS abstraction. Keys are full object keys; use
// TenantStore for tenant-scoped access. Delete is idempotent: deleting a
// missing key succeeds.
type Store interface {
	Put(ctx context.Context, key string, r io.Reader, opts PutOptions) (Object, error)
	Get(ctx context.Context, key string) (io.ReadCloser, Object, error)
	Delete(ctx context.Context, key string) error
	Stat(ctx context.Context, key string) (Object, error)
	List(ctx context.Context, prefix string, opts ListOptions) (ListResult, error)
}

func normalizeLimit(limit int) int {
	if limit <= 0 || limit > DefaultListLimit {
		return DefaultListLimit
	}
	return limit
}

// ValidateKey checks a full object key. Keys are slash-separated, must not
// be absolute, and must not contain empty, "." or ".." segments, backslashes
// or control characters.
func ValidateKey(key string) error {
	if key == "" || len(key) > MaxKeyBytes {
		return fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	if strings.ContainsAny(key, "\\\x00") {
		return fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	for _, r := range key {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: %q", ErrInvalidKey, key)
		}
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("%w: %q", ErrInvalidKey, key)
		}
	}
	return nil
}

// validatePrefix accepts "" (list everything) and partial-segment prefixes,
// following S3 prefix semantics, while still rejecting traversal.
func validatePrefix(prefix string) error {
	if prefix == "" {
		return nil
	}
	if len(prefix) > MaxKeyBytes || strings.ContainsAny(prefix, "\\\x00") {
		return fmt.Errorf("%w: prefix %q", ErrInvalidKey, prefix)
	}
	for _, r := range prefix {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: prefix %q", ErrInvalidKey, prefix)
		}
	}
	for _, seg := range strings.Split(strings.TrimSuffix(prefix, "/"), "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("%w: prefix %q", ErrInvalidKey, prefix)
		}
	}
	return nil
}

func validatePutOptions(opts PutOptions) error {
	if opts.Size < -1 {
		return fmt.Errorf("%w: size %d", ErrSizeMismatch, opts.Size)
	}
	if strings.ContainsAny(opts.ContentType, "\r\n") {
		return fmt.Errorf("%w: content type", ErrInvalidMetadata)
	}
	for k, v := range opts.Metadata {
		if k == "" || strings.ToLower(k) != k || strings.ContainsAny(k, " \t\r\n:") {
			return fmt.Errorf("%w: key %q must be lowercase without spaces", ErrInvalidMetadata, k)
		}
		if strings.ContainsAny(v, "\r\n") {
			return fmt.Errorf("%w: value for %q", ErrInvalidMetadata, k)
		}
	}
	return nil
}

// TenantPrefix returns the key prefix isolating one tenant's assets.
func TenantPrefix(tenantID int64) string {
	return "tenants/" + strconv.FormatInt(tenantID, 10) + "/"
}

func validCategory(category string) bool {
	if category == "" || len(category) > 64 {
		return false
	}
	for i, r := range category {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case (r == '-' || r == '_') && i > 0:
		default:
			return false
		}
	}
	return true
}

// TenantKey builds tenants/{tenantID}/{category}/{parts...}. Parts may
// contain slashes; every segment is validated.
func TenantKey(tenantID int64, category string, parts ...string) (string, error) {
	if tenantID <= 0 {
		return "", fmt.Errorf("%w: id %d", ErrInvalidTenant, tenantID)
	}
	if !validCategory(category) {
		return "", fmt.Errorf("%w: category %q", ErrInvalidKey, category)
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("%w: missing object name", ErrInvalidKey)
	}
	key := TenantPrefix(tenantID) + category + "/" + strings.Join(parts, "/")
	if err := ValidateKey(key); err != nil {
		return "", err
	}
	return key, nil
}

// ParseTenantKey splits a tenant key into tenant id and the remainder after
// tenants/{tenantID}/.
func ParseTenantKey(key string) (tenantID int64, rest string, err error) {
	if err := ValidateKey(key); err != nil {
		return 0, "", err
	}
	segs := strings.SplitN(key, "/", 3)
	if len(segs) != 3 || segs[0] != "tenants" || segs[2] == "" {
		return 0, "", fmt.Errorf("%w: not a tenant key %q", ErrInvalidKey, key)
	}
	id, convErr := strconv.ParseInt(segs[1], 10, 64)
	if convErr != nil || id <= 0 || strconv.FormatInt(id, 10) != segs[1] {
		return 0, "", fmt.Errorf("%w: tenant segment %q", ErrInvalidTenant, segs[1])
	}
	return id, segs[2], nil
}

// ValidateTenantKey ensures key belongs to tenantID. Use it whenever a key
// arrives from storage or a request before acting on it.
func ValidateTenantKey(tenantID int64, key string) error {
	if tenantID <= 0 {
		return fmt.Errorf("%w: id %d", ErrInvalidTenant, tenantID)
	}
	owner, _, err := ParseTenantKey(key)
	if err != nil {
		return err
	}
	if owner != tenantID {
		return fmt.Errorf("%w: key %q does not belong to tenant %d", ErrInvalidTenant, key, tenantID)
	}
	return nil
}

// TenantStore scopes a Store to one tenant. Relative keys look like
// "images/2026-12-08/abc.png"; the tenant prefix is added and enforced on
// every operation, so a tenant cannot address another tenant's objects.
type TenantStore struct {
	store    Store
	tenantID int64
}

func NewTenantStore(store Store, tenantID int64) (*TenantStore, error) {
	if store == nil {
		return nil, fmt.Errorf("%w: nil store", ErrInvalidConfig)
	}
	if tenantID <= 0 {
		return nil, fmt.Errorf("%w: id %d", ErrInvalidTenant, tenantID)
	}
	return &TenantStore{store: store, tenantID: tenantID}, nil
}

func (t *TenantStore) TenantID() int64 { return t.tenantID }

// Key converts a relative key to the full tenant-isolated key.
func (t *TenantStore) Key(rel string) (string, error) {
	if err := ValidateKey(rel); err != nil {
		return "", err
	}
	// First relative segment is the category; keep it to the same alphabet
	// TenantKey enforces so keys stay uniform.
	category, _, _ := strings.Cut(rel, "/")
	if !validCategory(category) {
		return "", fmt.Errorf("%w: category %q", ErrInvalidKey, category)
	}
	return TenantPrefix(t.tenantID) + rel, nil
}

func (t *TenantStore) Put(ctx context.Context, rel string, r io.Reader, opts PutOptions) (Object, error) {
	key, err := t.Key(rel)
	if err != nil {
		return Object{}, err
	}
	return t.store.Put(ctx, key, r, opts)
}

func (t *TenantStore) Get(ctx context.Context, rel string) (io.ReadCloser, Object, error) {
	key, err := t.Key(rel)
	if err != nil {
		return nil, Object{}, err
	}
	return t.store.Get(ctx, key)
}

func (t *TenantStore) Delete(ctx context.Context, rel string) error {
	key, err := t.Key(rel)
	if err != nil {
		return err
	}
	return t.store.Delete(ctx, key)
}

func (t *TenantStore) Stat(ctx context.Context, rel string) (Object, error) {
	key, err := t.Key(rel)
	if err != nil {
		return Object{}, err
	}
	return t.store.Stat(ctx, key)
}

// List lists under a relative prefix ("" lists the whole tenant). Returned
// object keys are full keys; strip TenantPrefix(tenantID) for display.
func (t *TenantStore) List(ctx context.Context, relPrefix string, opts ListOptions) (ListResult, error) {
	if err := validatePrefix(relPrefix); err != nil {
		return ListResult{}, err
	}
	return t.store.List(ctx, TenantPrefix(t.tenantID)+relPrefix, opts)
}

// Config selects a Store implementation.
type Config struct {
	Driver    string // "local" or "s3"
	LocalRoot string
	S3        S3Config
}

// New builds a Store from Config.
func New(cfg Config) (Store, error) {
	switch cfg.Driver {
	case "local":
		return NewLocalStore(cfg.LocalRoot)
	case "s3":
		return NewS3Store(cfg.S3)
	default:
		return nil, fmt.Errorf("%w: unknown driver %q", ErrInvalidConfig, cfg.Driver)
	}
}
