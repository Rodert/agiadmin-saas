package httpapi

import (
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
		if text, ok := value.(string); ok && (text == "super-secret-value" || text == "AKIAIOSFODNN7EXAMPLE") {
			t.Fatalf("view leaks credential in %s", key)
		}
	}
	if view["configured"] != true || view["secret_configured"] != true {
		t.Fatalf("view flags wrong: %v", view)
	}
	if view["access_key_masked"] != "AKIA****LE" {
		t.Fatalf("access key mask = %v", view["access_key_masked"])
	}
}
