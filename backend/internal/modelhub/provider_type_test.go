package modelhub

import "testing"

func TestValidProviderType(t *testing.T) {
	for _, ok := range []string{"openai", "claude", "grok", "deepseek", "demo", "OpenAI"} {
		if !ValidProviderType(ok) {
			t.Fatalf("ValidProviderType(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "gemini", "relay", "openai-compat"} {
		if ValidProviderType(bad) {
			t.Fatalf("ValidProviderType(%q) = true", bad)
		}
	}
}
