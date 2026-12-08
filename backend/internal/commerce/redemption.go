package commerce

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"io"
	"strings"
)

// Redemption codes are bearer instruments worth points, so they are
// generated from a CSPRNG with ~75 bits of entropy (15 payload symbols
// from a 32-symbol alphabet) plus one checksum symbol that catches
// transcription typos before any database lookup.
//
// Only the SHA-256 hash of the normalised code is stored. An unsalted
// fast hash is appropriate here precisely because the code is
// high-entropy random, unlike a human password; the plaintext is shown
// to the issuer once and never persisted.
//
// Display form groups the 16 symbols as XXXX-XXXX-XXXX-XXXX. The alphabet
// excludes I, L, O and U to avoid visual confusion.
const redemptionAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// RedemptionCodeSymbols is the number of symbols in a code, checksum
// included. RedemptionCodePayloadSymbols is the random part.
const (
	RedemptionCodeSymbols        = 16
	RedemptionCodePayloadSymbols = 15
)

// GenerateRedemptionCode creates a new code using crypto/rand and returns
// the display form and the hash to store.
func GenerateRedemptionCode() (plain string, hash string, err error) {
	return GenerateRedemptionCodeFrom(rand.Reader)
}

// GenerateRedemptionCodeFrom is GenerateRedemptionCode with an explicit
// entropy source, for tests. Each payload symbol consumes one byte:
// 256 is an exact multiple of 32, so byte % 32 is unbiased.
func GenerateRedemptionCodeFrom(r io.Reader) (plain string, hash string, err error) {
	if r == nil {
		return "", "", invalidf("entropy source must not be nil")
	}
	buf := make([]byte, RedemptionCodePayloadSymbols)
	if _, err := io.ReadFull(r, buf); err != nil {
		return "", "", err
	}
	symbols := make([]byte, 0, RedemptionCodeSymbols)
	for _, b := range buf {
		symbols = append(symbols, redemptionAlphabet[int(b)%len(redemptionAlphabet)])
	}
	symbols = append(symbols, redemptionAlphabet[redemptionChecksum(symbols)])
	normalised := string(symbols)
	return FormatRedemptionCode(normalised), HashRedemptionCode(normalised), nil
}

// redemptionChecksum is the weighted sum of payload symbol values mod 32.
// Weights 1..15 make single-symbol substitutions and most transpositions
// detectable.
func redemptionChecksum(payload []byte) int {
	sum := 0
	for i, c := range payload {
		sum += (i + 1) * strings.IndexByte(redemptionAlphabet, c)
	}
	return sum % len(redemptionAlphabet)
}

// FormatRedemptionCode renders a normalised 16-symbol code in display
// form XXXX-XXXX-XXXX-XXXX. Input that is not a valid normalised code is
// returned unchanged; validate with NormalizeRedemptionCode first.
func FormatRedemptionCode(normalised string) string {
	if len(normalised) != RedemptionCodeSymbols {
		return normalised
	}
	parts := make([]string, 0, 4)
	for i := 0; i < RedemptionCodeSymbols; i += 4 {
		parts = append(parts, normalised[i:i+4])
	}
	return strings.Join(parts, "-")
}

// NormalizeRedemptionCode canonicalises user input: upper-case, hyphens
// and spaces removed. It validates length, alphabet and checksum, so a
// mistyped code is rejected before any lookup.
func NormalizeRedemptionCode(input string) (string, error) {
	var b strings.Builder
	for _, r := range strings.TrimSpace(input) {
		switch {
		case r == '-' || r == ' ':
			continue
		case r >= 'a' && r <= 'z':
			b.WriteRune(r - 'a' + 'A')
		default:
			b.WriteRune(r)
		}
	}
	code := b.String()
	if len(code) != RedemptionCodeSymbols {
		return "", invalidf("redemption code must have %d symbols, got %d",
			RedemptionCodeSymbols, len(code))
	}
	for i := 0; i < len(code); i++ {
		if strings.IndexByte(redemptionAlphabet, code[i]) < 0 {
			return "", invalidf("redemption code contains invalid symbol %q", code[i])
		}
	}
	want := redemptionAlphabet[redemptionChecksum([]byte(code[:RedemptionCodePayloadSymbols]))]
	if code[RedemptionCodePayloadSymbols] != want {
		return "", invalidf("redemption code checksum mismatch")
	}
	return code, nil
}

// HashRedemptionCode returns the hex SHA-256 of a normalised code. Call
// NormalizeRedemptionCode first for user input.
func HashRedemptionCode(normalised string) string {
	sum := sha256.Sum256([]byte(normalised))
	return hex.EncodeToString(sum[:])
}

// VerifyRedemptionCode checks user input against a stored hash in
// constant time. Malformed input (including checksum failure) and hash
// mismatch both return false; the caller cannot distinguish them, which
// is intentional.
func VerifyRedemptionCode(input, storedHash string) bool {
	normalised, err := NormalizeRedemptionCode(input)
	if err != nil {
		return false
	}
	candidate := HashRedemptionCode(normalised)
	if len(candidate) != len(storedHash) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(storedHash)) == 1
}

// IssuerType identifies who issued a redemption code.
type IssuerType string

const (
	IssuerPlatform IssuerType = "platform"
	IssuerTenant   IssuerType = "tenant"
)

// Valid reports whether t is a known issuer type.
func (t IssuerType) Valid() bool { return t == IssuerPlatform || t == IssuerTenant }

// RedemptionTerms binds a code to its issuer, its tenant site and its
// value. A code is redeemable only on its own tenant's site, whoever
// issued it; issuer type and issuer ID must be recorded.
type RedemptionTerms struct {
	IssuerType IssuerType
	// IssuerID is the platform admin ID for platform-issued codes, or the
	// tenant ID for tenant-issued codes.
	IssuerID int64
	// TenantID is the only tenant site where the code may be redeemed.
	TenantID int64
	// Points is the credited amount; must be positive.
	Points Points
}

// Validate checks the terms are internally consistent. For tenant-issued
// codes the issuer must be that same tenant.
func (t RedemptionTerms) Validate() error {
	if !t.IssuerType.Valid() {
		return invalidf("unknown issuer type %q", string(t.IssuerType))
	}
	if t.IssuerID <= 0 {
		return invalidf("issuer ID must be positive: %d", t.IssuerID)
	}
	if t.TenantID <= 0 {
		return invalidf("tenant ID must be positive: %d", t.TenantID)
	}
	if t.IssuerType == IssuerTenant && t.IssuerID != t.TenantID {
		return invalidf("tenant-issued code issuer %d does not match tenant %d",
			t.IssuerID, t.TenantID)
	}
	if t.Points <= 0 {
		return invalidf("redemption points must be positive: %d", int64(t.Points))
	}
	return nil
}

// CanRedeemAt reports whether the code may be redeemed on the given
// tenant site. Invalid terms redeem nowhere.
func (t RedemptionTerms) CanRedeemAt(tenantID int64) bool {
	return t.Validate() == nil && tenantID == t.TenantID
}
