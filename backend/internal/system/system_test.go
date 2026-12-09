package system

import (
	"strings"
	"testing"
)

func TestScopeValid(t *testing.T) {
	tests := []struct {
		name  string
		scope Scope
		want  bool
	}{
		{name: "platform", scope: PlatformScope(), want: true},
		{name: "tenant", scope: TenantScope(7), want: true},
		{name: "tenant needs positive id", scope: TenantScope(0), want: false},
		{name: "platform id must be zero", scope: Scope{Type: "platform", ID: 1}, want: false},
		{name: "unknown scope", scope: Scope{Type: "global", ID: 0}, want: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := test.scope.Valid(); got != test.want {
				t.Fatalf("Scope.Valid() = %t, want %t for %+v", got, test.want, test.scope)
			}
		})
	}
}

func TestValidCode(t *testing.T) {
	tests := []struct {
		value string
		want  bool
	}{
		{value: "overview", want: true},
		{value: "image-prices", want: true},
		{value: "role_2", want: true},
		{value: "", want: false},
		{value: "UpperCase", want: false},
		{value: "-starts-with-dash", want: false},
		{value: "has space", want: false},
		{value: "dot.name", want: false},
		{value: strings.Repeat("a", 65), want: false},
	}

	for _, test := range tests {
		if got := ValidCode(test.value); got != test.want {
			t.Errorf("ValidCode(%q) = %t, want %t", test.value, got, test.want)
		}
	}
}

func TestNormalizeStatus(t *testing.T) {
	if got := normalizeStatus("disabled"); got != "disabled" {
		t.Fatalf("normalizeStatus(disabled) = %q", got)
	}
	for _, value := range []string{"", "active", "unexpected"} {
		if got := normalizeStatus(value); got != "active" {
			t.Errorf("normalizeStatus(%q) = %q, want active", value, got)
		}
	}
}

func TestUniqueStrings(t *testing.T) {
	got := uniqueStrings([]string{"owner", "", "viewer", "owner", "viewer"})
	want := []string{"owner", "viewer"}
	if len(got) != len(want) {
		t.Fatalf("uniqueStrings() = %#v, want %#v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("uniqueStrings() = %#v, want %#v", got, want)
		}
	}
}
