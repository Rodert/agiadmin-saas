package payment

import (
	"bytes"
	"context"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// WeChatConfig carries one merchant's WeChat Pay APIv3 settings. It is used
// as a fallback for fields the per-order GatewayOrder and Credentials do not
// supply, so a shared gateway can still serve many tenant merchants (tenant
// self-collection) while a single-merchant deployment can configure once.
//
// Field mapping when values come from the existing gateway types instead:
//
//	GatewayOrder.MerchantNo  = MchID
//	GatewayOrder.AppID       = AppID
//	GatewayOrder.NotifyURL   = NotifyURL
//	GatewayOrder.GatewayURL  = GatewayURL (API base, default below)
//	GatewayOrder.UpstreamType = "native" (empty also means Native)
//	GatewayOrder.AmountMinor = amount in fen; Currency must be CNY, scale 2
//	Credentials.Secret       = APIv3Key (exactly 32 bytes)
//	Credentials.PrivateKey   = SerialNo + ":" + PrivateKey (PEM or base64 DER)
//	Credentials.ProviderPublicKey = SerialNo + ":" + PlatformPublicKey
//	                                (PEM or base64 DER; a platform
//	                                certificate PEM is also accepted)
type WeChatConfig struct {
	MchID             string
	AppID             string
	SerialNo          string // merchant certificate serial, used to sign requests
	PrivateKey        string // merchant private key, PEM or base64 DER
	APIv3Key          string // 32-byte APIv3 key, decrypts notifications
	PlatformSerialNo  string // WeChat Pay public key ID (PUB_KEY_ID_...) or platform cert serial
	PlatformPublicKey string // WeChat Pay public key, PEM or base64 DER
	NotifyURL         string
	GatewayURL        string // API base; defaults to https://api.mch.weixin.qq.com
}

const wechatDefaultGateway = "https://api.mch.weixin.qq.com"

// WeChat implements WeChat Pay APIv3 Native checkout (code_url for QR
// rendering), order query, and notification verification/decryption.
//
// JSAPI is not implemented: it needs the payer's openid, which the current
// GatewayOrder has no field for, so UpstreamType "jsapi" returns
// ErrUnavailable rather than guessing. Query and Verify are trade-type
// agnostic and would work for JSAPI orders created elsewhere.
//
// Callback integration: WeChat notifications are a JSON body plus
// Wechatpay-* headers, which the form-based Gateway.Verify cannot carry
// directly. The HTTP handler must pack them into url.Values under the keys
// wechatpay_timestamp, wechatpay_nonce, wechatpay_signature,
// wechatpay_serial and body (raw JSON), optionally plus out_trade_no.
// Prefer VerifyNotification when the handler has headers and body at hand.
// Because the notification body is encrypted and carries no plaintext order
// number, the handler must route by merchant (for example a per-merchant
// notify path) to resolve credentials, then may use
// PeekWeChatNotificationOutTradeNo to find the order before verifying.
type WeChat struct {
	Client *http.Client
	Config WeChatConfig

	now func() time.Time // tests only
}

// WeChatNotification is one raw APIv3 callback: headers plus unparsed body.
// Body must be the exact bytes received; the signature covers them.
type WeChatNotification struct {
	Timestamp string
	Nonce     string
	Signature string
	Serial    string
	Body      []byte
}

// WeChatError is an error response from WeChat Pay. Code is the upstream
// machine-readable code (for example PARAM_ERROR or SYSTEM_ERROR) so callers
// can decide whether a retry or a query compensation is appropriate. It never
// contains credentials.
type WeChatError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *WeChatError) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("wechat pay request failed: status %d", e.StatusCode)
	}
	return fmt.Sprintf("wechat pay request failed: status %d %s: %s", e.StatusCode, e.Code, e.Message)
}

type wechatResolved struct {
	mchID       string
	appID       string
	serialNo    string
	notifyURL   string
	gateway     *url.URL
	privateKey  *rsa.PrivateKey
	apiV3Key    []byte
	platformKey *rsa.PublicKey
	platformSN  string
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// resolve merges per-order values over Config defaults and validates the
// result. Anything missing or malformed is ErrUnavailable, matching Alipay:
// the payment option is not usable as configured.
func (w WeChat) resolve(order GatewayOrder, credentials Credentials) (wechatResolved, error) {
	if order.Currency != "CNY" || order.AmountScale != 2 {
		return wechatResolved{}, ErrUnavailable
	}
	if order.AmountMinor <= 0 || !validWeChatOutTradeNo(order.PayNo) {
		return wechatResolved{}, ErrInvalid
	}
	cfg := wechatResolved{
		mchID:     strings.TrimSpace(firstNonEmpty(order.MerchantNo, w.Config.MchID)),
		appID:     strings.TrimSpace(firstNonEmpty(order.AppID, w.Config.AppID)),
		serialNo:  strings.TrimSpace(w.Config.SerialNo),
		notifyURL: strings.TrimSpace(firstNonEmpty(order.NotifyURL, w.Config.NotifyURL)),
	}
	if cfg.mchID == "" || len(cfg.mchID) > 32 || strings.ContainsAny(cfg.mchID, " \t\r\n") ||
		cfg.appID == "" || len(cfg.appID) > 32 || strings.ContainsAny(cfg.appID, " \t\r\n") {
		return wechatResolved{}, ErrUnavailable
	}
	gateway, err := httpsURL(firstNonEmpty(order.GatewayURL, w.Config.GatewayURL, wechatDefaultGateway))
	if err != nil || gateway.RawQuery != "" {
		return wechatResolved{}, ErrUnavailable
	}
	cfg.gateway = gateway

	privateMaterial := firstNonEmpty(credentials.PrivateKey, w.Config.PrivateKey)
	privateKey, err := parseWeChatPrivateKey(privateMaterial)
	if err != nil {
		return wechatResolved{}, ErrUnavailable
	}
	cfg.privateKey = privateKey
	// The merchant serial signs requests. It may be supplied as
	// "<serial>:<key>" in PrivateKey when Config is shared across tenants.
	if serial, _, ok := splitWeChatSerialKey(privateMaterial); ok {
		cfg.serialNo = serial
	}
	if !validWeChatSerial(cfg.serialNo) {
		return wechatResolved{}, ErrUnavailable
	}

	apiV3Key := firstNonEmpty(credentials.Secret, w.Config.APIv3Key)
	if len(apiV3Key) != 32 {
		return wechatResolved{}, ErrUnavailable
	}
	cfg.apiV3Key = []byte(apiV3Key)

	platformMaterial := firstNonEmpty(credentials.ProviderPublicKey, w.Config.PlatformPublicKey)
	cfg.platformSN = strings.TrimSpace(w.Config.PlatformSerialNo)
	if serial, _, ok := splitWeChatSerialKey(platformMaterial); ok {
		cfg.platformSN = serial
	}
	platformKey, err := parseWeChatPublicKey(platformMaterial)
	if err != nil || !validWeChatSerial(cfg.platformSN) {
		return wechatResolved{}, ErrUnavailable
	}
	cfg.platformKey = platformKey
	return cfg, nil
}

// validWeChatOutTradeNo restricts to the subset of WeChat's allowed charset
// that the payment identifier rules already permit: 6-32 of [0-9A-Za-z_-].
func validWeChatOutTradeNo(payNo string) bool {
	if len(payNo) < 6 || len(payNo) > 32 {
		return false
	}
	for _, r := range payNo {
		if r < '0' || r > '9' && r < 'A' || r > 'Z' && r < 'a' || r > 'z' {
			if r != '_' && r != '-' {
				return false
			}
		}
	}
	return true
}

func validWeChatSerial(serial string) bool {
	if serial == "" || len(serial) > 128 {
		return false
	}
	for _, r := range serial {
		if r < '0' || r > '9' && r < 'A' || r > 'Z' && r < 'a' || r > 'z' {
			if r != '_' && r != '-' {
				return false
			}
		}
	}
	return true
}

// splitWeChatSerialKey splits "<serial>:<key material>". PEM and base64 DER
// never contain a colon, so the first colon is unambiguous.
func splitWeChatSerialKey(material string) (serial, key string, ok bool) {
	serial, key, found := strings.Cut(strings.TrimSpace(material), ":")
	if !found || !validWeChatSerial(strings.TrimSpace(serial)) || strings.TrimSpace(key) == "" {
		return "", material, false
	}
	return strings.TrimSpace(serial), strings.TrimSpace(key), true
}

func wechatKeyDER(material string) (der []byte, pemType string, err error) {
	_, material, _ = splitWeChatSerialKey(material)
	material = strings.TrimSpace(material)
	if material == "" {
		return nil, "", ErrUnavailable
	}
	if strings.Contains(material, "-----BEGIN") {
		block, _ := pem.Decode([]byte(material))
		if block == nil {
			return nil, "", ErrUnavailable
		}
		return block.Bytes, block.Type, nil
	}
	compact := strings.Join(strings.Fields(material), "")
	if der, err := base64.StdEncoding.DecodeString(compact); err == nil {
		return der, "", nil
	}
	der, err = base64.RawStdEncoding.DecodeString(compact)
	if err != nil {
		return nil, "", ErrUnavailable
	}
	return der, "", nil
}

func parseWeChatPrivateKey(material string) (*rsa.PrivateKey, error) {
	der, _, err := wechatKeyDER(material)
	if err != nil {
		return nil, err
	}
	if parsed, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		if key, ok := parsed.(*rsa.PrivateKey); ok && key.N.BitLen() >= 2048 {
			return key, nil
		}
		return nil, ErrUnavailable
	}
	key, err := x509.ParsePKCS1PrivateKey(der)
	if err != nil || key.N.BitLen() < 2048 {
		return nil, ErrUnavailable
	}
	return key, nil
}

func parseWeChatPublicKey(material string) (*rsa.PublicKey, error) {
	der, pemType, err := wechatKeyDER(material)
	if err != nil {
		return nil, err
	}
	if pemType == "CERTIFICATE" {
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			return nil, ErrUnavailable
		}
		if key, ok := cert.PublicKey.(*rsa.PublicKey); ok && key.N.BitLen() >= 2048 {
			return key, nil
		}
		return nil, ErrUnavailable
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, ErrUnavailable
	}
	if key, ok := parsed.(*rsa.PublicKey); ok && key.N.BitLen() >= 2048 {
		return key, nil
	}
	return nil, ErrUnavailable
}

func (w WeChat) clock() time.Time {
	if w.now != nil {
		return w.now()
	}
	return time.Now()
}

// Checkout creates a Native order and returns its code_url, which the caller
// renders as a QR code. AmountMinor is already in fen and is sent unchanged.
func (w WeChat) Checkout(ctx context.Context, order GatewayOrder, credentials Credentials) (string, error) {
	if upstream := strings.ToLower(strings.TrimSpace(order.UpstreamType)); upstream != "" && upstream != "native" {
		return "", ErrUnavailable
	}
	if strings.TrimSpace(order.Subject) == "" || len(order.Subject) > 127 {
		return "", ErrInvalid
	}
	cfg, err := w.resolve(order, credentials)
	if err != nil {
		return "", err
	}
	if _, err := httpsURL(cfg.notifyURL); err != nil {
		return "", ErrUnavailable
	}
	payload := map[string]any{
		"appid":        cfg.appID,
		"mchid":        cfg.mchID,
		"description":  order.Subject,
		"out_trade_no": order.PayNo,
		"notify_url":   cfg.notifyURL,
		"amount":       map[string]any{"total": order.AmountMinor, "currency": "CNY"},
	}
	body, err := w.do(ctx, cfg, http.MethodPost, "/v3/pay/transactions/native", nil, payload)
	if err != nil {
		return "", err
	}
	var result struct {
		CodeURL string `json:"code_url"`
	}
	if err := json.Unmarshal(body, &result); err != nil || !strings.HasPrefix(result.CodeURL, "weixin://") {
		return "", errors.New("wechat checkout response invalid")
	}
	return result.CodeURL, nil
}

// Query fetches the order by merchant order number. An order WeChat has
// never seen returns an error wrapping both ErrNotFound and *WeChatError.
func (w WeChat) Query(ctx context.Context, order GatewayOrder, credentials Credentials) (Trade, error) {
	cfg, err := w.resolve(order, credentials)
	if err != nil {
		return Trade{}, err
	}
	query := url.Values{"mchid": {cfg.mchID}}
	body, err := w.do(ctx, cfg, http.MethodGet, "/v3/pay/transactions/out-trade-no/"+order.PayNo, query, nil)
	if err != nil {
		return Trade{}, err
	}
	var tx wechatTransaction
	if err := json.Unmarshal(body, &tx); err != nil {
		return Trade{}, errors.New("wechat query response invalid")
	}
	return cfg.trade(order, tx)
}

// Verify adapts the form-based gateway interface to a WeChat notification.
// See the WeChat type comment for the required form keys.
func (w WeChat) Verify(ctx context.Context, order GatewayOrder, credentials Credentials, form url.Values) (Trade, error) {
	if !singleValues(form) {
		return Trade{}, ErrUnverified
	}
	for key := range form {
		switch key {
		case "wechatpay_timestamp", "wechatpay_nonce", "wechatpay_signature", "wechatpay_serial", "body", "out_trade_no":
		default:
			return Trade{}, ErrUnverified
		}
	}
	trade, err := w.VerifyNotification(ctx, order, credentials, WeChatNotification{
		Timestamp: form.Get("wechatpay_timestamp"),
		Nonce:     form.Get("wechatpay_nonce"),
		Signature: form.Get("wechatpay_signature"),
		Serial:    form.Get("wechatpay_serial"),
		Body:      []byte(form.Get("body")),
	})
	if err != nil {
		return Trade{}, err
	}
	if claimed := form.Get("out_trade_no"); claimed != "" && claimed != trade.PayNo {
		return Trade{}, ErrUnverified
	}
	return trade, nil
}

// VerifyNotification verifies the callback signature with the configured
// WeChat Pay public key, decrypts the resource with the APIv3 key
// (AES-256-GCM), and checks the transaction against the original order.
// Only TRANSACTION.SUCCESS notifications are accepted.
func (w WeChat) VerifyNotification(_ context.Context, order GatewayOrder, credentials Credentials, notification WeChatNotification) (Trade, error) {
	cfg, err := w.resolve(order, credentials)
	if err != nil {
		return Trade{}, err
	}
	if notification.Serial != cfg.platformSN || len(notification.Body) == 0 || len(notification.Body) > 64<<10 {
		return Trade{}, ErrUnverified
	}
	if err := w.verifyWeChatSignature(cfg, notification.Timestamp, notification.Nonce, notification.Body, notification.Signature); err != nil {
		return Trade{}, err
	}
	envelope, plaintext, err := decryptWeChatResource(cfg.apiV3Key, notification.Body)
	if err != nil || envelope.EventType != "TRANSACTION.SUCCESS" ||
		envelope.ResourceType != "encrypt-resource" || envelope.Resource.OriginalType != "transaction" {
		return Trade{}, ErrUnverified
	}
	var tx wechatTransaction
	if err := json.Unmarshal(plaintext, &tx); err != nil {
		return Trade{}, ErrUnverified
	}
	trade, err := cfg.trade(order, tx)
	if err != nil || trade.State != Paid {
		return Trade{}, ErrUnverified
	}
	return trade, nil
}

// PeekWeChatNotificationOutTradeNo decrypts a notification only far enough
// to learn which order it claims to be about, so the handler can look the
// order up. The result is untrusted: nothing may be fulfilled until
// VerifyNotification has checked the signature and the order details.
func PeekWeChatNotificationOutTradeNo(apiV3Key string, body []byte) (string, error) {
	if len(apiV3Key) != 32 || len(body) == 0 || len(body) > 64<<10 {
		return "", ErrUnverified
	}
	_, plaintext, err := decryptWeChatResource([]byte(apiV3Key), body)
	if err != nil {
		return "", ErrUnverified
	}
	var tx struct {
		OutTradeNo string `json:"out_trade_no"`
	}
	if err := json.Unmarshal(plaintext, &tx); err != nil || !validWeChatOutTradeNo(tx.OutTradeNo) {
		return "", ErrUnverified
	}
	return tx.OutTradeNo, nil
}

type wechatEnvelope struct {
	EventType    string `json:"event_type"`
	ResourceType string `json:"resource_type"`
	Resource     struct {
		OriginalType   string `json:"original_type"`
		Algorithm      string `json:"algorithm"`
		Ciphertext     string `json:"ciphertext"`
		AssociatedData string `json:"associated_data"`
		Nonce          string `json:"nonce"`
	} `json:"resource"`
}

func decryptWeChatResource(apiV3Key, body []byte) (wechatEnvelope, []byte, error) {
	var envelope wechatEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return envelope, nil, ErrUnverified
	}
	resource := envelope.Resource
	if resource.Algorithm != "AEAD_AES_256_GCM" || len(resource.Nonce) != 12 || resource.Ciphertext == "" {
		return envelope, nil, ErrUnverified
	}
	ciphertext, err := base64.StdEncoding.DecodeString(resource.Ciphertext)
	if err != nil {
		return envelope, nil, ErrUnverified
	}
	block, err := aes.NewCipher(apiV3Key)
	if err != nil {
		return envelope, nil, ErrUnverified
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return envelope, nil, ErrUnverified
	}
	plaintext, err := gcm.Open(nil, []byte(resource.Nonce), ciphertext, []byte(resource.AssociatedData))
	if err != nil {
		return envelope, nil, ErrUnverified
	}
	return envelope, plaintext, nil
}

type wechatTransaction struct {
	AppID         string `json:"appid"`
	MchID         string `json:"mchid"`
	OutTradeNo    string `json:"out_trade_no"`
	TransactionID string `json:"transaction_id"`
	TradeState    string `json:"trade_state"`
	Amount        *struct {
		Total    int64  `json:"total"`
		Currency string `json:"currency"`
	} `json:"amount"`
}

// trade validates a query or notification transaction against the original
// order. Amounts stay in fen end to end; no yuan conversion happens here.
func (cfg wechatResolved) trade(order GatewayOrder, tx wechatTransaction) (Trade, error) {
	if tx.AppID != cfg.appID || tx.MchID != cfg.mchID || tx.OutTradeNo != order.PayNo ||
		tx.Amount == nil || tx.Amount.Currency != "CNY" || tx.Amount.Total != order.AmountMinor {
		return Trade{}, ErrUnverified
	}
	switch tx.TradeState {
	case "SUCCESS":
		if tx.TransactionID == "" || len(tx.TransactionID) > 128 {
			return Trade{}, ErrUnverified
		}
		return Trade{PayNo: tx.OutTradeNo, TransactionID: tx.TransactionID,
			Currency: "CNY", PaidMinor: tx.Amount.Total, State: Paid}, nil
	case "NOTPAY", "USERPAYING":
		return Trade{PayNo: tx.OutTradeNo, State: Pending}, nil
	case "CLOSED", "REVOKED":
		return Trade{PayNo: tx.OutTradeNo, State: Closed}, nil
	default:
		// REFUND, PAYERROR and anything unknown must not be guessed into a
		// state the receipt flow would act on.
		return Trade{}, ErrUnverified
	}
}

// do signs and sends one APIv3 request and verifies the response signature.
// Successful responses must carry a valid signature; error responses are
// checked when signed, but an unsigned error body is only ever used for
// diagnostics, never for payment state.
func (w WeChat) do(ctx context.Context, cfg wechatResolved, method, path string, query url.Values, payload any) ([]byte, error) {
	var body []byte
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, ErrInvalid
		}
		body = encoded
	}
	endpoint := *cfg.gateway
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + path
	endpoint.RawPath = ""
	if query != nil {
		endpoint.RawQuery = query.Encode()
	}
	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		return nil, errors.New("wechat request failed")
	}
	nonce := hex.EncodeToString(nonceBytes)
	timestamp := strconv.FormatInt(w.clock().Unix(), 10)
	message := method + "\n" + endpoint.RequestURI() + "\n" + timestamp + "\n" + nonce + "\n" + string(body) + "\n"
	digest := sha256.Sum256([]byte(message))
	signature, err := rsa.SignPKCS1v15(rand.Reader, cfg.privateKey, crypto.SHA256, digest[:])
	if err != nil {
		return nil, errors.New("wechat request signing failed")
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint.String(), reader)
	if err != nil {
		return nil, ErrInvalid
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "agiadmin-payment/1.0")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", fmt.Sprintf(
		`WECHATPAY2-SHA256-RSA2048 mchid=%q,nonce_str=%q,timestamp=%q,serial_no=%q,signature=%q`,
		cfg.mchID, nonce, timestamp, cfg.serialNo, base64.StdEncoding.EncodeToString(signature)))

	resp, err := gatewayHTTPClient(w.Client).Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("wechat request failed")
	}
	defer resp.Body.Close()
	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10+1))
	if err != nil || len(responseBody) > 64<<10 {
		return nil, errors.New("wechat response invalid")
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if err := w.verifyResponse(cfg, resp.Header, responseBody, true); err != nil {
			return nil, err
		}
		return responseBody, nil
	}
	if err := w.verifyResponse(cfg, resp.Header, responseBody, false); err != nil {
		return nil, err
	}
	var upstream struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(responseBody, &upstream)
	if len(upstream.Message) > 256 {
		upstream.Message = upstream.Message[:256]
	}
	wechatErr := &WeChatError{StatusCode: resp.StatusCode, Code: upstream.Code, Message: upstream.Message}
	if upstream.Code == "ORDER_NOT_EXIST" {
		return nil, fmt.Errorf("%w: %w", ErrNotFound, wechatErr)
	}
	return nil, wechatErr
}

func (w WeChat) verifyResponse(cfg wechatResolved, header http.Header, body []byte, required bool) error {
	timestamp := header.Get("Wechatpay-Timestamp")
	nonce := header.Get("Wechatpay-Nonce")
	signature := header.Get("Wechatpay-Signature")
	serial := header.Get("Wechatpay-Serial")
	if timestamp == "" && nonce == "" && signature == "" && serial == "" {
		if required {
			return ErrUnverified
		}
		return nil
	}
	if serial != cfg.platformSN {
		return ErrUnverified
	}
	return w.verifyWeChatSignature(cfg, timestamp, nonce, body, signature)
}

// verifyWeChatSignature checks freshness (5 minutes, per WeChat guidance)
// and the RSA-SHA256 signature over "timestamp\nnonce\nbody\n".
func (w WeChat) verifyWeChatSignature(cfg wechatResolved, timestamp, nonce string, body []byte, signature string) error {
	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil || nonce == "" || signature == "" {
		return ErrUnverified
	}
	if skew := w.clock().Unix() - seconds; skew > 300 || skew < -300 {
		return ErrUnverified
	}
	decoded, err := base64.StdEncoding.DecodeString(signature)
	if err != nil {
		return ErrUnverified
	}
	message := timestamp + "\n" + nonce + "\n" + string(body) + "\n"
	digest := sha256.Sum256([]byte(message))
	if err := rsa.VerifyPKCS1v15(cfg.platformKey, crypto.SHA256, digest[:], decoded); err != nil {
		return ErrUnverified
	}
	return nil
}
