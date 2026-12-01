package payment

import (
	"context"
	"crypto/md5"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// EasyPay supports the submit.php and api.php protocol with MD5 signatures.
type EasyPay struct {
	Client *http.Client
}

func (e EasyPay) Checkout(_ context.Context, order GatewayOrder, credentials Credentials) (string, error) {
	if strings.ContainsAny(order.Subject, "&=") {
		return "", ErrInvalid
	}
	endpoint, err := easyPayURL(order, credentials, "/submit.php")
	if err != nil {
		return "", err
	}
	form := url.Values{
		"pid": {order.MerchantNo}, "type": {order.UpstreamType}, "out_trade_no": {order.PayNo},
		"notify_url": {order.NotifyURL}, "name": {order.Subject},
		"money": {decimalAmount(order.AmountMinor, order.AmountScale)},
	}
	if order.ReturnURL != "" {
		form.Set("return_url", order.ReturnURL)
	}
	form.Set("sign", easyPaySign(form, credentials.Secret))
	form.Set("sign_type", "MD5")
	endpoint.RawQuery = form.Encode()
	return endpoint.String(), nil
}

func easyPayURL(order GatewayOrder, credentials Credentials, path string) (*url.URL, error) {
	endpoint, err := httpsURL(order.GatewayURL)
	if err != nil || endpoint.RawQuery != "" || order.MerchantNo == "" || credentials.Secret == "" || order.UpstreamType == "" {
		return nil, ErrUnavailable
	}
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + path
	endpoint.RawPath = ""
	return endpoint, nil
}

func easyPaySign(form url.Values, secret string) string {
	keys := make([]string, 0, len(form))
	for key := range form {
		if key != "sign" && key != "sign_type" && form.Get(key) != "" {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys))
	for _, key := range keys {
		pairs = append(pairs, key+"="+form.Get(key))
	}
	signature := md5.Sum([]byte(strings.Join(pairs, "&") + secret))
	return hex.EncodeToString(signature[:])
}

func (e EasyPay) Verify(_ context.Context, order GatewayOrder, credentials Credentials, form url.Values) (Trade, error) {
	if credentials.Secret == "" || !singleValues(form) || !strings.EqualFold(form.Get("sign_type"), "MD5") {
		return Trade{}, ErrUnverified
	}
	// Delimiters in callback values would make the signed field boundaries ambiguous.
	for key := range form {
		switch key {
		case "pid", "trade_no", "out_trade_no", "type", "name", "money", "currency", "trade_status", "param", "sign", "sign_type":
			if strings.ContainsAny(form.Get(key), "&=") {
				return Trade{}, ErrUnverified
			}
		default:
			return Trade{}, ErrUnverified
		}
	}
	expected := easyPaySign(form, credentials.Secret)
	if subtle.ConstantTimeCompare([]byte(expected), []byte(strings.ToLower(form.Get("sign")))) != 1 ||
		form.Get("pid") != order.MerchantNo || form.Get("type") != order.UpstreamType ||
		form.Get("trade_status") != "TRADE_SUCCESS" {
		return Trade{}, ErrUnverified
	}
	return easyPayTrade(order, form.Get("out_trade_no"), form.Get("trade_no"), form.Get("money"), form.Get("currency"))
}

func (e EasyPay) Query(ctx context.Context, order GatewayOrder, credentials Credentials) (Trade, error) {
	endpoint, err := easyPayURL(order, credentials, "/api.php")
	if err != nil {
		return Trade{}, err
	}
	endpoint.RawQuery = url.Values{
		"act": {"order"}, "pid": {order.MerchantNo}, "key": {credentials.Secret}, "out_trade_no": {order.PayNo},
	}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return Trade{}, ErrInvalid
	}
	resp, err := gatewayHTTPClient(e.Client).Do(req)
	if err != nil {
		// The upstream protocol carries credentials in the query string.
		return Trade{}, errors.New("easypay query request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Trade{}, errors.New("easypay query rejected")
	}
	var result struct {
		Code        easyPayValue `json:"code"`
		Status      easyPayValue `json:"status"`
		TradeStatus string       `json:"trade_status"`
		PayNo       easyPayValue `json:"out_trade_no"`
		TradeNo     easyPayValue `json:"trade_no"`
		PID         easyPayValue `json:"pid"`
		Type        string       `json:"type"`
		Money       easyPayValue `json:"money"`
		Currency    string       `json:"currency"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&result); err != nil || result.Code != "1" {
		return Trade{}, errors.New("easypay query response invalid")
	}
	if string(result.PayNo) != order.PayNo ||
		(result.PID != "" && string(result.PID) != order.MerchantNo) ||
		(result.Type != "" && result.Type != order.UpstreamType) {
		return Trade{}, ErrUnverified
	}
	switch result.TradeStatus {
	case "TRADE_SUCCESS", "TRADE_FINISHED":
		return easyPayTrade(order, string(result.PayNo), string(result.TradeNo), string(result.Money), result.Currency)
	case "TRADE_CLOSED":
		return Trade{PayNo: order.PayNo, State: Closed}, nil
	case "WAIT_BUYER_PAY":
		return Trade{PayNo: order.PayNo, State: Pending}, nil
	case "":
		switch result.Status {
		case "0":
			return Trade{PayNo: order.PayNo, State: Pending}, nil
		case "1":
			return easyPayTrade(order, string(result.PayNo), string(result.TradeNo), string(result.Money), result.Currency)
		}
	}
	return Trade{}, ErrUnverified
}

func easyPayTrade(order GatewayOrder, payNo, tradeNo, money, currency string) (Trade, error) {
	if currency == "" {
		currency = order.Currency
	}
	amount, err := minorAmount(money, order.AmountScale)
	if err != nil {
		return Trade{}, err
	}
	return Trade{PayNo: payNo, TransactionID: tradeNo, Currency: currency, State: Paid, PaidMinor: amount}, nil
}

// EasyPay's PHP responses can encode an amount or ID as either a number or a string.
type easyPayValue string

func (v *easyPayValue) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		return json.Unmarshal(data, (*string)(v))
	}
	var number json.Number
	if err := json.Unmarshal(data, &number); err != nil {
		return err
	}
	*v = easyPayValue(number)
	return nil
}
