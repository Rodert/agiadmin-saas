package payment

import (
	"encoding/json"
	"testing"
)

func TestCredentialsSnakeCaseJSON(t *testing.T) {
	var c Credentials
	if err := json.Unmarshal([]byte(`{"secret":"s","private_key":"k","provider_public_key":"p"}`), &c); err != nil {
		t.Fatal(err)
	}
	if c.Secret != "s" || c.PrivateKey != "k" || c.ProviderPublicKey != "p" {
		t.Fatalf("snake_case decode = %+v", c)
	}
	var legacy Credentials
	if err := json.Unmarshal([]byte(`{"Secret":"s","PrivateKey":"k","ProviderPublicKey":"p"}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy != c {
		t.Fatalf("legacy decode = %+v; want %+v", legacy, c)
	}
}

func TestValidateGatewayURL(t *testing.T) {
	for _, ok := range []string{"", "https://pay.example.com", "http://localhost:8080", "http://127.0.0.1:8080"} {
		if err := ValidateGatewayURL(ok); err != nil {
			t.Fatalf("ValidateGatewayURL(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"http://pay.example.com", "ftp://pay.example.com", "https://user@pay.example.com"} {
		if err := ValidateGatewayURL(bad); err == nil {
			t.Fatalf("ValidateGatewayURL(%q) unexpectedly ok", bad)
		}
	}
}
