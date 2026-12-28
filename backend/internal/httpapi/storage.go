package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"agiadmin/backend/internal/objectstorage"
	"agiadmin/backend/internal/tenantstorage"
)

// Tenant object storage settings: each tenant stores generated assets
// in its own R2/OSS/S3 bucket. The secret is encrypted at rest and
// never echoed; access key and secret are masked/flagged only, and
// an empty value on save/test keeps the stored one (same convention
// as channel secrets).
func (s *server) storageRoutes(mux routeRegistrar, platform bool, protect adminGuard) {
	if platform {
		return // platform sees the read-only overview in alerting.go
	}
	mux.HandleFunc("GET /v1/admin/tenant-storage/config", protect("tenant-storage", s.getStorageConfig))
	mux.HandleFunc("PUT /v1/admin/tenant-storage/config", protect("tenant-storage-write", s.saveStorageConfig))
	mux.HandleFunc("POST /v1/admin/tenant-storage/test", protect("tenant-storage-write", s.testStorageConfig))
}

type storageConfigInput struct {
	Provider        string `json:"provider"`
	Endpoint        string `json:"endpoint"`
	Bucket          string `json:"bucket"`
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key"`
	PublicBaseURL   string `json:"public_base_url"`
	Region          string `json:"region"`
	PathStyle       bool   `json:"path_style"`
	QuotaBytes      int64  `json:"quota_bytes"`
	RetentionDays   int    `json:"retention_days"`
}

// cleared reports the explicit "remove my storage config" form: no
// provider and no identifying fields at all.
func (in storageConfigInput) cleared() bool {
	return strings.TrimSpace(in.Provider) == "" && strings.TrimSpace(in.Endpoint) == "" &&
		strings.TrimSpace(in.Bucket) == "" && strings.TrimSpace(in.AccessKeyID) == "" &&
		strings.TrimSpace(in.SecretAccessKey) == ""
}

// mergeStorageInput overlays the submitted form on the stored config.
// Empty access_key_id / secret_access_key keep the stored values so
// the masked form can be saved without re-typing credentials; every
// other field is taken as submitted.
func mergeStorageInput(stored tenantstorage.Config, in storageConfigInput) objectstorage.Config {
	cfg := objectstorage.Config{
		Provider:        in.Provider,
		Endpoint:        in.Endpoint,
		Bucket:          in.Bucket,
		AccessKeyID:     in.AccessKeyID,
		SecretAccessKey: in.SecretAccessKey,
		PublicBaseURL:   in.PublicBaseURL,
		Region:          in.Region,
		PathStyle:       in.PathStyle,
	}
	if strings.TrimSpace(cfg.AccessKeyID) == "" {
		cfg.AccessKeyID = stored.AccessKeyID
	}
	if strings.TrimSpace(cfg.SecretAccessKey) == "" {
		cfg.SecretAccessKey = stored.SecretAccessKey
	}
	return cfg.Normalize()
}

func storageConfigView(cfg tenantstorage.Config) map[string]any {
	return map[string]any{
		"configured":        cfg.Configured(),
		"provider":          cfg.Provider,
		"endpoint":          cfg.Endpoint,
		"bucket":            cfg.Bucket,
		"access_key_id":     cfg.AccessKeyID,
		"access_key_masked": tenantstorage.MaskSecret(cfg.AccessKeyID),
		"secret_configured": cfg.SecretConfigured,
		"public_base_url":   cfg.PublicBaseURL,
		"region":            cfg.Region,
		"path_style":        cfg.PathStyle,
		"quota_bytes":       cfg.QuotaBytes,
		"used_bytes":        cfg.UsedBytes,
		"retention_days":    cfg.RetentionDays,
	}
}

func (s *server) getStorageConfig(w http.ResponseWriter, r *http.Request, scopeID int64, _ adminActor) {
	cfg, err := tenantstorage.Load(r.Context(), s.db, scopeID, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, 200, storageConfigView(cfg))
}

func (s *server) saveStorageConfig(w http.ResponseWriter, r *http.Request, scopeID int64, _ adminActor) {
	var in storageConfigInput
	if !s.decode(w, r, &in) {
		return
	}
	if in.cleared() {
		if err := tenantstorage.Clear(r.Context(), s.db, scopeID); err != nil {
			s.fail(w, r, err)
			return
		}
		cfg, err := tenantstorage.Load(r.Context(), s.db, scopeID, nil)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		reply(w, 200, storageConfigView(cfg))
		return
	}
	stored, err := tenantstorage.Load(r.Context(), s.db, scopeID, s.cfg.TokenKey)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	cfg := mergeStorageInput(stored, in)
	if err := cfg.Validate(); err != nil {
		reply(w, 400, map[string]string{"error": "invalid_storage_config", "message": err.Error()})
		return
	}
	if in.QuotaBytes < 0 || in.RetentionDays < 0 {
		reply(w, 400, map[string]string{"error": "invalid_storage_config", "message": "quota_bytes and retention_days must not be negative"})
		return
	}
	if err := tenantstorage.Save(r.Context(), s.db, scopeID, cfg, in.QuotaBytes, in.RetentionDays, s.cfg.TokenKey); err != nil {
		s.fail(w, r, err)
		return
	}
	saved, err := tenantstorage.Load(r.Context(), s.db, scopeID, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, 200, storageConfigView(saved))
}

// testStorageConfig probes the submitted (or, for empty credential
// fields, stored) config with a write-delete round trip. An
// empty body tests the stored config as-is.
func (s *server) testStorageConfig(w http.ResponseWriter, r *http.Request, scopeID int64, _ adminActor) {
	var in storageConfigInput
	if !s.decodeOptional(w, r, &in) {
		return
	}
	stored, err := tenantstorage.Load(r.Context(), s.db, scopeID, s.cfg.TokenKey)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	cfg := stored.Config
	if !in.cleared() {
		cfg = mergeStorageInput(stored, in)
	}
	if err := cfg.Validate(); err != nil {
		reply(w, 400, map[string]string{"error": "invalid_storage_config", "message": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := objectstorage.NewClient(cfg).TestConnection(ctx); err != nil {
		var statusErr *objectstorage.StatusError
		if errors.As(err, &statusErr) {
			reply(w, 400, map[string]any{
				"error": "storage_test_failed", "message": statusErr.Error(), "status": statusErr.Status, "code": statusErr.Code,
			})
			return
		}
		reply(w, 400, map[string]string{"error": "storage_test_failed", "message": err.Error()})
		return
	}
	reply(w, 200, map[string]any{
		"ok": true, "provider": cfg.Provider, "bucket": cfg.Bucket,
		"public_base_url": cfg.PublicBaseURL,
	})
}

var errStorageNotConfigured = errors.New("storage_not_configured")

// requireTenantStorage is the pre-acceptance gate for image
// generation: without a complete tenant bucket config the request is
// rejected before any points are frozen.
func (s *server) requireTenantStorage(r *http.Request, tenantID int64) error {
	configured, err := tenantstorage.IsConfigured(r.Context(), s.db, tenantID)
	if err != nil {
		return err
	}
	if !configured {
		return errStorageNotConfigured
	}
	return nil
}
