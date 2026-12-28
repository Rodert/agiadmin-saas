package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

	"agiadmin/backend/internal/objectstorage"
	"agiadmin/backend/internal/tenantstorage"
)

func TestMergeStorageInputKeepsStoredCredentials(t *testing.T) {
	stored := tenantstorage.Config{SecretConfigured: true}
	stored.Config = objectstorage.Config{
		Provider: "r2", Endpoint: "https://acct.r2.cloudflarestorage.com",
		Bucket: "images", AccessKeyID: "stored-ak", SecretAccessKey: "stored-sk",
		PublicBaseURL: "https://img.example.com", Region: "auto",
	}
	// Masked form resubmitted with empty credential fields.
	merged := mergeStorageInput(stored, storageConfigInput{
		Provider: "r2", Endpoint: "https://acct.r2.cloudflarestorage.com",
		Bucket: "images-2", PublicBaseURL: "https://img.example.com",
	})
	if merged.AccessKeyID != "stored-ak" || merged.SecretAccessKey != "stored-sk" {
		t.Fatalf("credentials not kept: %+v", merged)
	}
	if merged.Bucket != "images-2" || !merged.Configured() {
		t.Fatalf("merged config wrong: %+v", merged)
	}
	// Explicit new credentials replace the stored ones.
	merged = mergeStorageInput(stored, storageConfigInput{
		Provider: "oss", Endpoint: "https://s3.oss-cn-hangzhou.aliyuncs.com",
		Bucket: "b", AccessKeyID: "new-ak", SecretAccessKey: "new-sk", Region: "cn-hangzhou",
	})
	if merged.AccessKeyID != "new-ak" || merged.SecretAccessKey != "new-sk" || merged.Region != "cn-hangzhou" {
		t.Fatalf("credentials not replaced: %+v", merged)
	}
}

func TestStorageConfigClearedForm(t *testing.T) {
	if !(storageConfigInput{}).cleared() {
		t.Fatal("empty form must mean clear")
	}
	if (storageConfigInput{Provider: "r2"}).cleared() {
		t.Fatal("partial form must not mean clear")
	}
}

func TestStorageConfigViewNeverEchoesSecret(t *testing.T) {
	cfg := tenantstorage.Config{SecretConfigured: true, QuotaBytes: 10, UsedBytes: 3, RetentionDays: 30}
	cfg.Config = objectstorage.Config{
		Provider: "r2", Endpoint: "https://acct.r2.cloudflarestorage.com", Bucket: "images",
		AccessKeyID: "AKIAIOSFODNN7EXAMPLE", SecretAccessKey: "super-secret-value",
		PublicBaseURL: "https://img.example.com", Region: "auto",
	}
	view := storageConfigView(cfg)
	for key, value := range view {
		if text, ok := value.(string); ok && text == "super-secret-value" {
			t.Fatalf("view leaks secret in %s", key)
		}
	}
	// The tenant's own form echoes the access key id so the saved
	// config can be reviewed and edited after a page refresh; only
	// the secret stays hidden.
	if view["access_key_id"] != "AKIAIOSFODNN7EXAMPLE" {
		t.Fatalf("access_key_id not echoed for editing: %v", view["access_key_id"])
	}
	if view["configured"] != true || view["secret_configured"] != true {
		t.Fatalf("view flags wrong: %v", view)
	}
	if view["access_key_masked"] != "AKIA****LE" {
		t.Fatalf("access key mask = %v", view["access_key_masked"])
	}
}

// Regression: the tenant form submits quota_bytes/retention_days with
// every save/test; strict decoding must accept the full payload or
// saving and connection tests fail with a generic 400.
func TestStorageConfigInputAcceptsFullFormPayload(t *testing.T) {
	body := `{"provider":"r2","endpoint":"https://acct.r2.cloudflarestorage.com","bucket":"images","access_key_id":"ak","secret_access_key":"sk","public_base_url":"https://pub-x.r2.dev","region":"auto","path_style":true,"quota_bytes":1073741824,"retention_days":30}`
	dec := json.NewDecoder(strings.NewReader(body))
	dec.DisallowUnknownFields()
	var in storageConfigInput
	if err := dec.Decode(&in); err != nil {
		t.Fatalf("full form payload rejected: %v", err)
	}
	if in.QuotaBytes != 1073741824 || in.RetentionDays != 30 || !in.PathStyle {
		t.Fatalf("decoded wrong: %+v", in)
	}
}
