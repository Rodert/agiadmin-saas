package tenant

import "testing"

func TestIsPlatformHost(t *testing.T) {
	tests := []struct {
		name     string
		platform string
		host     string
		want     bool
	}{
		{name: "configured host", platform: "saas.example.com", host: "saas.example.com", want: true},
		{name: "case and trailing dot", platform: "SAAS.EXAMPLE.COM.", host: "saas.example.com.", want: true},
		{name: "localhost loopback ipv4", platform: "localhost", host: "127.0.0.1", want: true},
		{name: "localhost loopback ipv6", platform: "localhost", host: "::1", want: true},
		{name: "loopback only for localhost", platform: "saas.example.com", host: "127.0.0.1", want: false},
		{name: "tenant subdomain", platform: "localhost", host: "demo.localhost", want: false},
		{name: "unrelated host", platform: "saas.example.com", host: "attacker.example", want: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := IsPlatformHost(test.platform, test.host); got != test.want {
				t.Fatalf("IsPlatformHost(%q, %q) = %t, want %t", test.platform, test.host, got, test.want)
			}
		})
	}
}
