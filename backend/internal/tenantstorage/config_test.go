package tenantstorage

import (
	"bytes"
	"testing"

	"agiadmin/backend/internal/objectstorage"
)

func TestSecretEncryptionRoundTrip(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	cipherText, err := EncryptSecret(key, "tenant-secret-value")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(cipherText, []byte("tenant-secret-value")) {
		t.Fatal("ciphertext contains plaintext secret")
	}
	plain, err := DecryptSecret(key, cipherText)
	if err != nil || plain != "tenant-secret-value" {
		t.Fatalf("decrypt = %q, %v", plain, err)
	}
	if _, err := DecryptSecret([]byte("another-token-key-0123456789abcd"), cipherText); err == nil {
		t.Fatal("decrypt with wrong key must fail")
	}
	if _, err := EncryptSecret(nil, "x"); err == nil {
		t.Fatal("encrypt without token key must fail")
	}
}

// The image-submission gate reads the row without decrypting: a stored
// cipher must count as a present secret, and any missing field must
// keep the gate closed.
func TestConfiguredGateFromStoredRow(t *testing.T) {
	full := Config{SecretConfigured: true}
	full.Config = objectstorage.Config{
		Provider: "r2", Endpoint: "https://acct.r2.cloudflarestorage.com",
		Bucket: "images", AccessKeyID: "ak", PublicBaseURL: "https://img.example.com",
	}
	if !full.Configured() {
		t.Fatal("complete stored row must be configured without decryption")
	}
	noSecret := full
	noSecret.SecretConfigured = false
	if noSecret.Configured() {
		t.Fatal("row without secret cipher must not be configured")
	}
	if (Config{}).Configured() {
		t.Fatal("empty config must not be configured")
	}
}
