package httpapi

import (
	"agiadmin/backend/internal/config"
	"testing"
)

func TestRedemptionCodeCipherRoundTrip(t *testing.T) {
	s := &server{cfg: config.Server{TokenKey: []byte("test-token-key-at-least-32-bytes-long")}}
	cipherText, err := s.encryptCode("ABCD1234EFGH5678")
	if err != nil {
		t.Fatal(err)
	}
	if string(cipherText) == "ABCD1234EFGH5678" {
		t.Fatal("ciphertext must not be plaintext")
	}
	plain, err := s.decryptCode(cipherText)
	if err != nil || plain != "ABCD1234EFGH5678" {
		t.Fatalf("decrypt = %q, %v", plain, err)
	}
}
