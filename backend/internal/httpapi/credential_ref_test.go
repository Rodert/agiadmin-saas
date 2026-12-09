package httpapi

import "testing"

func TestPaymentCredentialEnv(t *testing.T) {
	cases := map[string]string{
		"tenant-1-wechat":       "PAYMENT_CREDENTIAL_TENANT_1_WECHAT",
		"PAYMENT_CREDENTIAL_T1": "PAYMENT_CREDENTIAL_T1",
		"payment_credential_t1": "PAYMENT_CREDENTIAL_T1",
		"DATABASE_URL":          "PAYMENT_CREDENTIAL_DATABASE_URL",
	}
	for ref, want := range cases {
		got, ok := paymentCredentialEnv(ref)
		if !ok || got != want {
			t.Fatalf("paymentCredentialEnv(%q) = %q,%v; want %q,true", ref, got, ok, want)
		}
	}
	for _, ref := range []string{"", "PAYMENT_CREDENTIAL_", "../etc/passwd", "a b", "a/b", "-x"} {
		if _, ok := paymentCredentialEnv(ref); ok {
			t.Fatalf("paymentCredentialEnv(%q) unexpectedly ok", ref)
		}
	}
}
