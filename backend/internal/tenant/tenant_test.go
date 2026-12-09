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

func TestIsLocalPlatformHost(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost": true, "127.0.0.1": true, "::1": true, "[::1]": true,
		"LOCALHOST.": true, "saas.example.com": false, "demo.localhost": false,
	} {
		if got := IsLocalPlatformHost(host); got != want {
			t.Errorf("IsLocalPlatformHost(%q) = %t, want %t", host, got, want)
		}
	}
}

func TestNormalizeCustomHost(t *testing.T) {
	valid := map[string]string{
		"Shop.Example.COM.": "shop.example.com",
		"a.b.example.com":   "a.b.example.com",
	}
	for in, want := range valid {
		got, err := NormalizeCustomHost("saas.example.com", in)
		if err != nil || got != want {
			t.Errorf("NormalizeCustomHost(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"", "localhost", "x.localhost", "saas.example.com", "demo.saas.example.com",
		"https://shop.example.com", "shop.example.com:8080", "shop_example.com",
		"-shop.example.com", "shop..example.com", "1.2.3.4", "nodot",
	} {
		if _, err := NormalizeCustomHost("saas.example.com", in); err == nil {
			t.Errorf("NormalizeCustomHost(%q) unexpectedly valid", in)
		}
	}
	if got := PlatformSubdomainHost("SaaS.Example.com.", "demo"); got != "demo.saas.example.com" {
		t.Errorf("PlatformSubdomainHost = %q", got)
	}
}
