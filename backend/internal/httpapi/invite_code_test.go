package httpapi

import (
	"regexp"
	"testing"
)

func TestRandomInviteCodeFormat(t *testing.T) {
	pattern := regexp.MustCompile(`^[ABCDEFGHJKLMNPQRSTUVWXYZ23456789]{8}$`)
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		code, err := randomInviteCode()
		if err != nil {
			t.Fatalf("randomInviteCode: %v", err)
		}
		if !pattern.MatchString(code) {
			t.Fatalf("invite code %q is not 8 random alphanumeric characters", code)
		}
		if !validInviteCode(code) {
			t.Fatalf("validInviteCode(%q) = false", code)
		}
		seen[code] = true
	}
	if len(seen) < 190 {
		t.Fatalf("invite codes look non-random: only %d distinct in 200 draws", len(seen))
	}
}

func TestValidInviteCodeRejectsLegacyFormat(t *testing.T) {
	for _, code := range []string{"u1-abcdef12", "u123-00000000", "", "SHORT", "TOOLONGCODE", "ABCD123O", "abcd1234"} {
		if validInviteCode(code) {
			t.Fatalf("validInviteCode(%q) = true, want false", code)
		}
	}
}
