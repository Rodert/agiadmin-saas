package payment

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/smartwalle/alipay/v3"
)

// Alipay implements desktop website checkout with RSA2 public-key verification.
type Alipay struct {
	Client *http.Client
}

func (a Alipay) client(order GatewayOrder, credentials Credentials) (*alipay.Client, error) {
	if order.Currency != "CNY" || order.AmountScale != 2 || order.AppID == "" || order.MerchantNo == "" ||
		credentials.PrivateKey == "" || credentials.ProviderPublicKey == "" {
		return nil, ErrUnavailable
	}
	if _, err := httpsURL(order.GatewayURL); err != nil {
		return nil, ErrUnavailable
	}
	client, err := alipay.New(order.AppID, credentials.PrivateKey, true,
		alipay.WithProductionGateway(order.GatewayURL), alipay.WithHTTPClient(gatewayHTTPClient(a.Client)))
	if err != nil {
		return nil, ErrUnavailable
	}
	if err := client.LoadAliPayPublicKey(credentials.ProviderPublicKey); err != nil {
		return nil, ErrUnavailable
	}
	return client, nil
}

func (a Alipay) Checkout(_ context.Context, order GatewayOrder, credentials Credentials) (string, error) {
	client, err := a.client(order, credentials)
	if err != nil {
		return "", err
	}
	param := alipay.TradePagePay{}
	param.OutTradeNo = order.PayNo
	param.Subject = order.Subject
	param.TotalAmount = decimalAmount(order.AmountMinor, order.AmountScale)
	param.SellerId = order.MerchantNo
	param.NotifyURL = order.NotifyURL
	param.ReturnURL = order.ReturnURL
	param.ProductCode = "FAST_INSTANT_TRADE_PAY"
	param.TimeoutExpress = "30m"
	checkout, err := client.TradePagePay(param)
	if err != nil {
		return "", errors.New("alipay checkout failed")
	}
	return checkout.String(), nil
}

func (a Alipay) Verify(ctx context.Context, order GatewayOrder, credentials Credentials, form url.Values) (Trade, error) {
	if !singleValues(form) || form.Get("sign_type") != "RSA2" || form.Get("alipay_cert_sn") != "" {
		return Trade{}, ErrUnverified
	}
	client, err := a.client(order, credentials)
	if err != nil {
		return Trade{}, err
	}
	event, err := client.DecodeNotification(ctx, form)
	if err != nil || event.AppId != order.AppID || event.SellerId != order.MerchantNo {
		return Trade{}, ErrUnverified
	}
	return alipayTrade(event.TradeStatus, event.OutTradeNo, event.TradeNo, event.TotalAmount, "CNY")
}

func (a Alipay) Query(ctx context.Context, order GatewayOrder, credentials Credentials) (Trade, error) {
	client, err := a.client(order, credentials)
	if err != nil {
		return Trade{}, err
	}
	result, err := client.TradeQuery(ctx, alipay.TradeQuery{OutTradeNo: order.PayNo})
	if err != nil || result == nil || !result.IsSuccess() {
		return Trade{}, errors.New("alipay query failed")
	}
	currency := result.TransCurrency
	if currency == "" {
		currency = "CNY"
	}
	return alipayTrade(result.TradeStatus, result.OutTradeNo, result.TradeNo, result.TotalAmount, currency)
}

func alipayTrade(status alipay.TradeStatus, payNo, tradeNo, amount, currency string) (Trade, error) {
	switch status {
	case alipay.TradeStatusWaitBuyerPay:
		return Trade{PayNo: payNo, State: Pending}, nil
	case alipay.TradeStatusClosed:
		return Trade{PayNo: payNo, State: Closed}, nil
	case alipay.TradeStatusSuccess, alipay.TradeStatusFinished:
		minor, err := minorAmount(amount, 2)
		if err != nil {
			return Trade{}, err
		}
		return Trade{PayNo: payNo, TransactionID: tradeNo, PaidMinor: minor, Currency: currency, State: Paid}, nil
	default:
		return Trade{}, ErrUnverified
	}
}

func gatewayHTTPClient(client *http.Client) *http.Client {
	if client == nil {
		client = http.DefaultClient
	}
	configured := *client
	if configured.Timeout == 0 {
		configured.Timeout = 10 * time.Second
	}
	configured.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &configured
}
