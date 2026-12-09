package commerce_test

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"agiadmin/backend/internal/commerce"
)

func TestRedemptionGenerateVerifyRoundTrip(t *testing.T) {
	plain, hash, err := commerce.GenerateRedemptionCode()
	if err != nil {
		t.Fatal(err)
	}
	// Display form XXXX-XXXX-XXXX-XXXX.
	if len(plain) != 19 || strings.Count(plain, "-") != 3 {
		t.Fatalf("plain code %q not in grouped display form", plain)
	}
	normalised, err := commerce.NormalizeRedemptionCode(plain)
	if err != nil {
		t.Fatal(err)
	}
	if len(normalised) != commerce.RedemptionCodeSymbols {
		t.Fatalf("normalised %q length = %d", normalised, len(normalised))
	}
	if hash != commerce.HashRedemptionCode(normalised) || len(hash) != 64 {
		t.Fatalf("hash %q is not hex SHA-256 of normalised code", hash)
	}
	if !commerce.VerifyRedemptionCode(plain, hash) {
		t.Fatal("VerifyRedemptionCode rejected the generated code")
	}
	// User input tolerance: lower-case, no hyphens, surrounding spaces.
	if !commerce.VerifyRedemptionCode(" "+strings.ToLower(normalised)+" ", hash) {
		t.Fatal("VerifyRedemptionCode rejected lower-case ungrouped input")
	}
	// A different code must not verify.
	other, _, err := commerce.GenerateRedemptionCode()
	if err != nil {
		t.Fatal(err)
	}
	if other != plain && commerce.VerifyRedemptionCode(other, hash) {
		t.Fatal("VerifyRedemptionCode accepted a different code")
	}
}

func TestRedemptionDeterministicEntropy(t *testing.T) {
	entropy := make([]byte, commerce.RedemptionCodePayloadSymbols)
	for i := range entropy {
		entropy[i] = byte(i) // symbols 0..14 of the alphabet
	}
	plain, hash, err := commerce.GenerateRedemptionCodeFrom(bytes.NewReader(entropy))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(plain, "0123-4567-89AB-CDE") {
		t.Fatalf("deterministic code = %q; want prefix 0123-4567-89AB-CDE", plain)
	}
	if !commerce.VerifyRedemptionCode(plain, hash) {
		t.Fatal("deterministic code does not verify")
	}
	// Entropy failure propagates; nil source is rejected.
	if _, _, err := commerce.GenerateRedemptionCodeFrom(bytes.NewReader([]byte{1})); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("short entropy error = %v; want ErrUnexpectedEOF", err)
	}
	if _, _, err := commerce.GenerateRedemptionCodeFrom(nil); !errors.Is(err, commerce.ErrInvalidInput) {
		t.Fatalf("nil entropy error = %v; want ErrInvalidInput", err)
	}
}

func TestRedemptionRejectsMalformedAndTampered(t *testing.T) {
	plain, hash, err := commerce.GenerateRedemptionCode()
	if err != nil {
		t.Fatal(err)
	}
	normalised, _ := commerce.NormalizeRedemptionCode(plain)
	// Flip the first payload symbol: checksum must catch it.
	replacement := byte('0')
	if normalised[0] == '0' {
		replacement = '1'
	}
	tampered := string(replacement) + normalised[1:]
	if _, err := commerce.NormalizeRedemptionCode(tampered); !errors.Is(err, commerce.ErrInvalidInput) {
		t.Fatalf("tampered code error = %v; want ErrInvalidInput", err)
	}
	if commerce.VerifyRedemptionCode(tampered, hash) {
		t.Fatal("tampered code verified")
	}
	for _, bad := range []string{"", "ABC", normalised + "0", "IIII-LLLL-OOOO-UUUU", "!!!!-!!!!-!!!!-!!!!"} {
		if _, err := commerce.NormalizeRedemptionCode(bad); !errors.Is(err, commerce.ErrInvalidInput) {
			t.Fatalf("NormalizeRedemptionCode(%q) error = %v; want ErrInvalidInput", bad, err)
		}
		if commerce.VerifyRedemptionCode(bad, hash) {
			t.Fatalf("malformed code %q verified", bad)
		}
	}
	if commerce.VerifyRedemptionCode(plain, "") || commerce.VerifyRedemptionCode(plain, "deadbeef") {
		t.Fatal("code verified against a bogus hash")
	}
}

func TestRedemptionTermsScope(t *testing.T) {
	platform := commerce.RedemptionTerms{
		IssuerType: commerce.IssuerPlatform, IssuerID: 1, TenantID: 42, Points: 1000,
	}
	if err := platform.Validate(); err != nil {
		t.Fatal(err)
	}
	if !platform.CanRedeemAt(42) || platform.CanRedeemAt(43) {
		t.Fatal("platform code must redeem only on its tenant site")
	}
	tenant := commerce.RedemptionTerms{
		IssuerType: commerce.IssuerTenant, IssuerID: 42, TenantID: 42, Points: 500,
	}
	if err := tenant.Validate(); err != nil || !tenant.CanRedeemAt(42) {
		t.Fatalf("tenant code terms = %v", err)
	}
	bad := []commerce.RedemptionTerms{
		{IssuerType: "nobody", IssuerID: 1, TenantID: 42, Points: 100},
		{IssuerType: commerce.IssuerPlatform, IssuerID: 0, TenantID: 42, Points: 100},
		{IssuerType: commerce.IssuerPlatform, IssuerID: 1, TenantID: 0, Points: 100},
		{IssuerType: commerce.IssuerPlatform, IssuerID: 1, TenantID: 42, Points: 0},
		{IssuerType: commerce.IssuerPlatform, IssuerID: 1, TenantID: 42, Points: -5},
		// Tenant-issued code whose issuer is a different tenant.
		{IssuerType: commerce.IssuerTenant, IssuerID: 7, TenantID: 42, Points: 100},
	}
	for _, terms := range bad {
		if err := terms.Validate(); !errors.Is(err, commerce.ErrInvalidInput) {
			t.Fatalf("terms %+v error = %v; want ErrInvalidInput", terms, err)
		}
		if terms.CanRedeemAt(terms.TenantID) {
			t.Fatalf("invalid terms %+v redeemable", terms)
		}
	}
}
