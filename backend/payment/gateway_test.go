package payment

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
)

func easyPayNotification(order GatewayOrder, transaction, money, secret string) url.Values {
	form := url.Values{"pid": {order.MerchantNo}, "out_trade_no": {order.PayNo}, "trade_no": {transaction},
		"type": {order.UpstreamType}, "money": {money}, "trade_status": {"TRADE_SUCCESS"}, "sign_type": {"MD5"}}
	form.Set("sign", easyPaySign(form, secret))
	return form
}

func TestEasyPayCheckoutQueryAndNotify(t *testing.T) {
	var lookup string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lookup = r.URL.Path
		q := r.URL.Query()
		if q.Get("pid") != "1001" || q.Get("key") != "a-secret" || q.Get("out_trade_no") != "payA" {
			t.Error("query didn't use the original order and merchant")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"code":1,"status":"1","pid":1001,"out_trade_no":"payA","trade_no":"gw-1","money":1.234567,"currency":"USDT"}`)
	}))
	defer server.Close()
	order := GatewayOrder{GatewayURL: server.URL + "/gateway", MerchantNo: "1001", UpstreamType: "usdt.trc20",
		PayNo: "payA", AmountMinor: 1234567, Currency: "USDT", AmountScale: 6, NotifyURL: "https://example.test/notify", Subject: "Top up"}
	gateway := EasyPay{Client: server.Client()}
	credentials := Credentials{Secret: "a-secret"}
	checkout, err := gateway.Checkout(t.Context(), order, credentials)
	if err != nil {
		t.Fatal(err)
	}
	payURL, err := url.Parse(checkout)
	if err != nil || payURL.Path != "/gateway/submit.php" || payURL.Query().Get("type") != "usdt.trc20" ||
		payURL.Query().Get("money") != "1.234567" || payURL.Query().Has("key") {
		t.Fatalf("unexpected checkout: %v", err)
	}
	trade, err := gateway.Query(t.Context(), order, credentials)
	if err != nil || trade.PaidMinor != order.AmountMinor || trade.Currency != "USDT" || lookup != "/gateway/api.php" {
		t.Fatalf("query trade=%+v err=%v path=%s", trade, err, lookup)
	}
	form := easyPayNotification(order, "gw-1", "1.234567", credentials.Secret)
	if result, err := gateway.Verify(t.Context(), order, credentials, form); err != nil || result.PaidMinor != order.AmountMinor {
		t.Fatalf("callback trade=%+v err=%v", result, err)
	}
	if _, err := gateway.Verify(t.Context(), order, Credentials{Secret: "b-secret"}, form); err == nil {
		t.Fatal("callback signed by another merchant accepted")
	}
	form.Set("name", "text&trade_status=TRADE_SUCCESS")
	form.Set("sign", easyPaySign(form, credentials.Secret))
	if _, err := gateway.Verify(t.Context(), order, credentials, form); err == nil {
		t.Fatal("ambiguous callback form accepted")
	}
}

func TestAlipayCheckoutAndRSAVerification(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	public, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	credentials := Credentials{PrivateKey: base64.StdEncoding.EncodeToString(private),
		ProviderPublicKey: base64.StdEncoding.EncodeToString(public)}
	order := GatewayOrder{GatewayURL: "https://alipay.example.test/gateway.do", AppID: "app1", MerchantNo: "seller1",
		PayNo: "pay1", AmountMinor: 500, Currency: "CNY", AmountScale: 2,
		Subject: "Top up", NotifyURL: "https://example.test/notify"}
	gateway := Alipay{}
	checkout, err := gateway.Checkout(t.Context(), order, credentials)
	if err != nil {
		t.Fatal(err)
	}
	payURL, err := url.Parse(checkout)
	if err != nil || payURL.Host != "alipay.example.test" || payURL.Query().Get("app_id") != order.AppID ||
		payURL.Query().Get("method") != "alipay.trade.page.pay" {
		t.Fatalf("unexpected checkout: %v", err)
	}
	form := url.Values{"app_id": {"app1"}, "seller_id": {"seller1"}, "out_trade_no": {"pay1"}, "trade_no": {"tx1"},
		"trade_status": {"TRADE_SUCCESS"}, "total_amount": {"5.00"}}
	parts := make([]string, 0, len(form))
	for k, v := range form {
		parts = append(parts, k+"="+v[0])
	}
	slices.Sort(parts)
	digest := sha256.Sum256([]byte(strings.Join(parts, "&")))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	form.Set("sign_type", "RSA2")
	form.Set("sign", base64.StdEncoding.EncodeToString(signature))
	if trade, err := gateway.Verify(context.Background(), order, credentials, form); err != nil || trade.PaidMinor != 500 {
		t.Fatalf("callback trade=%+v err=%v", trade, err)
	}
	order.AppID = "app2"
	if _, err := gateway.Verify(t.Context(), order, credentials, form); err == nil {
		t.Fatal("signed notification for the wrong app accepted")
	}
}

func TestMinorAmount(t *testing.T) {
	for _, input := range []string{"1.001", "+0.01", "1e2", "1.", "0.00", "92233720368547758.08"} {
		if _, err := minorAmount(input, 2); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
	for _, value := range []int64{1, 500, 9223372036854775807} {
		for _, scale := range []uint8{0, 2, 8} {
			if got, err := minorAmount(decimalAmount(value, scale), scale); err != nil || got != value {
				t.Errorf("amount %d scale %d returned %d %v", value, scale, got, err)
			}
		}
	}
}
