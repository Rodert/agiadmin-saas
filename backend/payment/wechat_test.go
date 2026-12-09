package payment

import (
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	wechatTestAPIv3Key    = "0123456789abcdef0123456789abcdef" // test only, 32 bytes
	wechatTestMchID       = "1900000109"
	wechatTestAppID       = "wxd678efh567hg6787"
	wechatTestSerial      = "TESTMERCHANTSERIAL01"
	wechatTestPlatformSN  = "PUB_KEY_ID_TESTPLATFORM01"
	wechatTestAmountMinor = 12345 // fen; must be sent unchanged, never as yuan
)

type wechatFixture struct {
	merchantKey   *rsa.PrivateKey
	platformKey   *rsa.PrivateKey
	credentials   Credentials
	order         GatewayOrder
	server        *httptest.Server
	requestErr    error
	nativeBody    map[string]any
	authorization string
}

var wechatAuthPattern = regexp.MustCompile(`^WECHATPAY2-SHA256-RSA2048 mchid="([^"]+)",nonce_str="([^"]+)",timestamp="([^"]+)",serial_no="([^"]+)",signature="([^"]+)"$`)

// newWeChatFixture starts a TLS fake of api.mch.weixin.qq.com that verifies
// request signatures with the merchant public key and signs every response
// with the platform key, mirroring APIv3.
func newWeChatFixture(t *testing.T) *wechatFixture {
	t.Helper()
	merchantKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	platformKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	privateDER, err := x509.MarshalPKCS8PrivateKey(merchantKey)
	if err != nil {
		t.Fatal(err)
	}
	platformDER, err := x509.MarshalPKIXPublicKey(&platformKey.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	f := &wechatFixture{
		merchantKey: merchantKey,
		platformKey: platformKey,
		credentials: Credentials{
			Secret:            wechatTestAPIv3Key,
			PrivateKey:        wechatTestSerial + ":" + string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER})),
			ProviderPublicKey: wechatTestPlatformSN + ":" + base64.StdEncoding.EncodeToString(platformDER),
		},
	}
	f.server = httptest.NewTLSServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.server.Close)
	f.order = GatewayOrder{
		GatewayURL: f.server.URL, MerchantNo: wechatTestMchID, AppID: wechatTestAppID,
		UpstreamType: "native", PayNo: "pay-wechat-1", AmountMinor: wechatTestAmountMinor,
		Currency: "CNY", AmountScale: 2, Subject: "Top up",
		NotifyURL: "https://example.test/payments/wechat/notify",
	}
	return f
}

func (f *wechatFixture) gateway() WeChat {
	return WeChat{Client: f.server.Client()}
}

func (f *wechatFixture) handle(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		f.requestErr = err
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	f.authorization = r.Header.Get("Authorization")
	if err := f.verifyRequestSignature(r, body); err != nil {
		f.requestErr = err
		f.respond(w, http.StatusUnauthorized, `{"code":"SIGN_ERROR","message":"sign error"}`)
		return
	}
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v3/pay/transactions/native":
		var payload map[string]any
		if err := json.Unmarshal(body, &payload); err != nil {
			f.requestErr = err
			f.respond(w, http.StatusBadRequest, `{"code":"PARAM_ERROR","message":"bad json"}`)
			return
		}
		f.nativeBody = payload
		switch payload["out_trade_no"] {
		case "pay-error-1":
			f.respond(w, http.StatusBadRequest, `{"code":"PARAM_ERROR","message":"amount invalid"}`)
		case "pay-badsig-1":
			f.respondSignedWith(w, http.StatusOK, `{"code_url":"weixin://wxpay/bizpayurl?pr=bad"}`, f.merchantKey)
		default:
			f.respond(w, http.StatusOK, `{"code_url":"weixin://wxpay/bizpayurl?pr=test123"}`)
		}
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v3/pay/transactions/out-trade-no/"):
		if r.URL.Query().Get("mchid") != wechatTestMchID {
			f.requestErr = fmt.Errorf("query mchid = %q", r.URL.Query().Get("mchid"))
		}
		payNo := strings.TrimPrefix(r.URL.Path, "/v3/pay/transactions/out-trade-no/")
		switch payNo {
		case "pay-missing-1":
			f.respond(w, http.StatusNotFound, `{"code":"ORDER_NOT_EXIST","message":"order not exist"}`)
		case "pay-pending-1":
			f.respond(w, http.StatusOK, wechatTransactionJSON(payNo, "NOTPAY", ""))
		default:
			f.respond(w, http.StatusOK, wechatTransactionJSON(payNo, "SUCCESS", "4200000000000000000000000001"))
		}
	default:
		f.requestErr = fmt.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		f.respond(w, http.StatusNotFound, `{"code":"RESOURCE_NOT_EXISTS","message":"not found"}`)
	}
}

func wechatTransactionJSON(payNo, state, transactionID string) string {
	return fmt.Sprintf(`{"appid":%q,"mchid":%q,"out_trade_no":%q,"transaction_id":%q,`+
		`"trade_type":"NATIVE","trade_state":%q,"amount":{"total":%d,"currency":"CNY","payer_total":%d,"payer_currency":"CNY"}}`,
		wechatTestAppID, wechatTestMchID, payNo, transactionID, state, wechatTestAmountMinor, wechatTestAmountMinor)
}

func (f *wechatFixture) verifyRequestSignature(r *http.Request, body []byte) error {
	match := wechatAuthPattern.FindStringSubmatch(r.Header.Get("Authorization"))
	if match == nil {
		return fmt.Errorf("malformed Authorization: %q", r.Header.Get("Authorization"))
	}
	mchID, nonce, timestamp, serial, signature := match[1], match[2], match[3], match[4], match[5]
	if mchID != wechatTestMchID || serial != wechatTestSerial {
		return fmt.Errorf("authorization mchid/serial = %q/%q", mchID, serial)
	}
	decoded, err := base64.StdEncoding.DecodeString(signature)
	if err != nil {
		return err
	}
	message := r.Method + "\n" + r.URL.RequestURI() + "\n" + timestamp + "\n" + nonce + "\n" + string(body) + "\n"
	digest := sha256.Sum256([]byte(message))
	return rsa.VerifyPKCS1v15(&f.merchantKey.PublicKey, crypto.SHA256, digest[:], decoded)
}

func (f *wechatFixture) respond(w http.ResponseWriter, status int, body string) {
	f.respondSignedWith(w, status, body, f.platformKey)
}

func (f *wechatFixture) respondSignedWith(w http.ResponseWriter, status int, body string, key *rsa.PrivateKey) {
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := "test-response-nonce"
	digest := sha256.Sum256([]byte(timestamp + "\n" + nonce + "\n" + body + "\n"))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		panic(err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Wechatpay-Timestamp", timestamp)
	w.Header().Set("Wechatpay-Nonce", nonce)
	w.Header().Set("Wechatpay-Serial", wechatTestPlatformSN)
	w.Header().Set("Wechatpay-Signature", base64.StdEncoding.EncodeToString(signature))
	w.WriteHeader(status)
	fmt.Fprint(w, body)
}

func TestWeChatNativeCheckoutSignsAndSendsFen(t *testing.T) {
	f := newWeChatFixture(t)
	codeURL, err := f.gateway().Checkout(t.Context(), f.order, f.credentials)
	if err != nil {
		t.Fatal(err)
	}
	if f.requestErr != nil {
		t.Fatalf("server rejected request signature: %v", f.requestErr)
	}
	if codeURL != "weixin://wxpay/bizpayurl?pr=test123" {
		t.Fatalf("code_url = %q", codeURL)
	}
	amount, ok := f.nativeBody["amount"].(map[string]any)
	if !ok || amount["total"] != float64(wechatTestAmountMinor) || amount["currency"] != "CNY" {
		t.Fatalf("amount = %#v, want total %d fen CNY", f.nativeBody["amount"], wechatTestAmountMinor)
	}
	for field, want := range map[string]string{
		"appid": wechatTestAppID, "mchid": wechatTestMchID, "description": "Top up",
		"out_trade_no": f.order.PayNo, "notify_url": f.order.NotifyURL,
	} {
		if f.nativeBody[field] != want {
			t.Errorf("%s = %#v, want %q", field, f.nativeBody[field], want)
		}
	}
}

func TestWeChatQueryStatesAndErrors(t *testing.T) {
	f := newWeChatFixture(t)
	gateway := f.gateway()

	trade, err := gateway.Query(t.Context(), f.order, f.credentials)
	if err != nil || f.requestErr != nil {
		t.Fatalf("query err=%v server=%v", err, f.requestErr)
	}
	if trade.State != Paid || trade.PaidMinor != wechatTestAmountMinor || trade.Currency != "CNY" ||
		trade.PayNo != f.order.PayNo || trade.TransactionID == "" {
		t.Fatalf("trade = %+v", trade)
	}

	pending := f.order
	pending.PayNo = "pay-pending-1"
	if trade, err := gateway.Query(t.Context(), pending, f.credentials); err != nil || trade.State != Pending {
		t.Fatalf("pending trade=%+v err=%v", trade, err)
	}

	missing := f.order
	missing.PayNo = "pay-missing-1"
	_, err = gateway.Query(t.Context(), missing, f.credentials)
	var wechatErr *WeChatError
	if !errors.Is(err, ErrNotFound) || !errors.As(err, &wechatErr) || wechatErr.Code != "ORDER_NOT_EXIST" {
		t.Fatalf("missing order err = %v", err)
	}

	bad := f.order
	bad.PayNo = "pay-error-1"
	_, err = gateway.Checkout(t.Context(), bad, f.credentials)
	if !errors.As(err, &wechatErr) || wechatErr.Code != "PARAM_ERROR" || wechatErr.StatusCode != http.StatusBadRequest {
		t.Fatalf("checkout error = %v", err)
	}

	// A response signed by the wrong key must never be trusted.
	forged := f.order
	forged.PayNo = "pay-badsig-1"
	if _, err := gateway.Checkout(t.Context(), forged, f.credentials); !errors.Is(err, ErrUnverified) {
		t.Fatalf("forged response err = %v", err)
	}
}

// wechatNotification builds a signed, AES-GCM-encrypted callback exactly as
// WeChat sends it, using the fixture platform key and the test APIv3 key.
func (f *wechatFixture) notification(t *testing.T, timestamp time.Time, plaintext string) (url.Values, []byte) {
	t.Helper()
	block, err := aes.NewCipher([]byte(wechatTestAPIv3Key))
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	nonce := "123456789012"
	ciphertext := gcm.Seal(nil, []byte(nonce), []byte(plaintext), []byte("transaction"))
	body, err := json.Marshal(map[string]any{
		"id": "test-notification-id", "create_time": "2026-12-08T14:40:09+08:00",
		"resource_type": "encrypt-resource", "event_type": "TRANSACTION.SUCCESS",
		"summary": "支付成功",
		"resource": map[string]any{
			"original_type": "transaction", "algorithm": "AEAD_AES_256_GCM",
			"ciphertext":      base64.StdEncoding.EncodeToString(ciphertext),
			"associated_data": "transaction", "nonce": nonce,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := strconv.FormatInt(timestamp.Unix(), 10)
	headerNonce := "test-callback-nonce"
	digest := sha256.Sum256([]byte(ts + "\n" + headerNonce + "\n" + string(body) + "\n"))
	signature, err := rsa.SignPKCS1v15(rand.Reader, f.platformKey, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{
		"wechatpay_timestamp": {ts},
		"wechatpay_nonce":     {headerNonce},
		"wechatpay_signature": {base64.StdEncoding.EncodeToString(signature)},
		"wechatpay_serial":    {wechatTestPlatformSN},
		"body":                {string(body)},
		"out_trade_no":        {f.order.PayNo},
	}
	return form, body
}

func TestWeChatCallbackVerifyAndDecrypt(t *testing.T) {
	f := newWeChatFixture(t)
	gateway := f.gateway()
	plaintext := wechatTransactionJSON(f.order.PayNo, "SUCCESS", "4200000000000000000000000002")
	form, body := f.notification(t, time.Now(), plaintext)

	if payNo, err := PeekWeChatNotificationOutTradeNo(wechatTestAPIv3Key, body); err != nil || payNo != f.order.PayNo {
		t.Fatalf("peek payNo=%q err=%v", payNo, err)
	}
	trade, err := gateway.Verify(t.Context(), f.order, f.credentials, form)
	if err != nil {
		t.Fatal(err)
	}
	if trade.State != Paid || trade.PaidMinor != wechatTestAmountMinor || trade.Currency != "CNY" ||
		trade.TransactionID != "4200000000000000000000000002" {
		t.Fatalf("trade = %+v", trade)
	}

	// Tampered body: signature no longer matches.
	tampered := url.Values{}
	for key, values := range form {
		tampered[key] = append([]string(nil), values...)
	}
	tampered.Set("body", strings.Replace(form.Get("body"), "TRANSACTION.SUCCESS", "TRANSACTION.SUCCESX", 1))
	if _, err := gateway.Verify(t.Context(), f.order, f.credentials, tampered); !errors.Is(err, ErrUnverified) {
		t.Fatalf("tampered callback err = %v", err)
	}

	// Wrong platform serial.
	wrongSerial := url.Values{}
	for key, values := range form {
		wrongSerial[key] = append([]string(nil), values...)
	}
	wrongSerial.Set("wechatpay_serial", "PUB_KEY_ID_OTHER")
	if _, err := gateway.Verify(t.Context(), f.order, f.credentials, wrongSerial); !errors.Is(err, ErrUnverified) {
		t.Fatalf("wrong serial err = %v", err)
	}

	// Stale timestamp, correctly signed, is a replay risk and is rejected.
	stale, _ := f.notification(t, time.Now().Add(-10*time.Minute), plaintext)
	if _, err := gateway.Verify(t.Context(), f.order, f.credentials, stale); !errors.Is(err, ErrUnverified) {
		t.Fatalf("stale callback err = %v", err)
	}

	// Decrypted amount that differs from the order is rejected even though
	// signature and decryption are valid.
	otherAmount := strings.Replace(plaintext, `"total":12345`, `"total":100`, 1)
	mismatch, _ := f.notification(t, time.Now(), otherAmount)
	if _, err := gateway.Verify(t.Context(), f.order, f.credentials, mismatch); !errors.Is(err, ErrUnverified) {
		t.Fatalf("amount mismatch err = %v", err)
	}

	// Wrong APIv3 key cannot decrypt.
	badKey := f.credentials
	badKey.Secret = "abcdef0123456789abcdef0123456789"
	if _, err := gateway.Verify(t.Context(), f.order, badKey, form); !errors.Is(err, ErrUnverified) {
		t.Fatalf("wrong APIv3 key err = %v", err)
	}
}

func TestWeChatConfigFallbackAndValidation(t *testing.T) {
	f := newWeChatFixture(t)
	// Single-merchant deployment: everything from Config, bare order.
	gateway := WeChat{Client: f.server.Client(), Config: WeChatConfig{
		MchID: wechatTestMchID, AppID: wechatTestAppID,
		SerialNo: wechatTestSerial, PrivateKey: strings.TrimPrefix(f.credentials.PrivateKey, wechatTestSerial+":"),
		APIv3Key: wechatTestAPIv3Key, PlatformSerialNo: wechatTestPlatformSN,
		PlatformPublicKey: strings.TrimPrefix(f.credentials.ProviderPublicKey, wechatTestPlatformSN+":"),
		NotifyURL:         f.order.NotifyURL, GatewayURL: f.server.URL,
	}}
	bare := GatewayOrder{PayNo: f.order.PayNo, AmountMinor: wechatTestAmountMinor,
		Currency: "CNY", AmountScale: 2, Subject: "Top up"}
	if _, err := gateway.Checkout(t.Context(), bare, Credentials{}); err != nil || f.requestErr != nil {
		t.Fatalf("config checkout err=%v server=%v", err, f.requestErr)
	}

	// JSAPI needs an openid the gateway order cannot carry yet.
	jsapi := f.order
	jsapi.UpstreamType = "jsapi"
	if _, err := f.gateway().Checkout(t.Context(), jsapi, f.credentials); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("jsapi err = %v", err)
	}

	// APIv3 key must be exactly 32 bytes.
	shortKey := f.credentials
	shortKey.Secret = "too-short"
	if _, err := f.gateway().Checkout(t.Context(), f.order, shortKey); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("short APIv3 key err = %v", err)
	}

	// Non-CNY / wrong scale is not a WeChat option.
	usd := f.order
	usd.Currency = "USD"
	if _, err := f.gateway().Checkout(t.Context(), usd, f.credentials); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("usd err = %v", err)
	}
}
