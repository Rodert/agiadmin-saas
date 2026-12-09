// Package payment handles checkout and confirmed receipts independently of fulfillment.
package payment

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrInvalid     = errors.New("invalid payment request")
	ErrUnavailable = errors.New("payment option unavailable")
	ErrNotFound    = errors.New("payment not found")
	ErrConflict    = errors.New("payment conflicts with the original request")
	ErrUnverified  = errors.New("payment could not be verified")
)

const (
	Pending = "pending"
	Paid    = "paid"
	Closed  = "closed"
)

var identifier = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")

type Method struct {
	PaymentKey  string
	DisplayName string
	Currency    string
	AmountScale uint8
}

type CreateRequest struct {
	TenantID    int64
	OrderType   string
	OrderNo     string
	RequestKey  string
	PaymentKey  string
	Currency    string
	AmountMinor int64
	Subject     string
}

type Payment struct {
	PayNo       string
	PaymentKey  string
	Currency    string
	AmountMinor int64
	State       string
	ExpiresAt   time.Time
	CheckoutURL string
}

type PaidReceipt struct {
	ID            int64
	TenantID      int64
	OrderType     string
	OrderNo       string
	PayNo         string
	TransactionID string
	Currency      string
	PaidMinor     int64
	AmountScale   uint8
}

// Credentials is the JSON stored in a PAYMENT_CREDENTIAL_* environment
// variable. Snake-case keys are canonical; legacy PascalCase keys are
// still accepted on decode.
type Credentials struct {
	Secret            string `json:"secret"`
	PrivateKey        string `json:"private_key"`
	ProviderPublicKey string `json:"provider_public_key"`
}

func (c *Credentials) UnmarshalJSON(data []byte) error {
	type plain Credentials
	var v plain
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	var legacy struct {
		Secret            string `json:"Secret"`
		PrivateKey        string `json:"PrivateKey"`
		ProviderPublicKey string `json:"ProviderPublicKey"`
	}
	if err := json.Unmarshal(data, &legacy); err != nil {
		return err
	}
	*c = Credentials(v)
	if c.Secret == "" {
		c.Secret = legacy.Secret
	}
	if c.PrivateKey == "" {
		c.PrivateKey = legacy.PrivateKey
	}
	if c.ProviderPublicKey == "" {
		c.ProviderPublicKey = legacy.ProviderPublicKey
	}
	return nil
}

type Options struct {
	NotifyURL          string
	ReturnURL          string
	Gateways           map[string]Gateway
	ResolveCredentials func(context.Context, string) (Credentials, error)
	OnPaid             func(context.Context, PaidReceipt) error
	Logger             *slog.Logger
}

// Gateway receives only the data needed to talk to an upstream account.
type Gateway interface {
	Checkout(context.Context, GatewayOrder, Credentials) (string, error)
	Query(context.Context, GatewayOrder, Credentials) (Trade, error)
	Verify(context.Context, GatewayOrder, Credentials, url.Values) (Trade, error)
}

type GatewayOrder struct {
	PayNo, GatewayURL, MerchantNo, AppID, UpstreamType string
	NotifyURL, ReturnURL, Subject, Currency            string
	AmountMinor                                        int64
	AmountScale                                        uint8
}

type Trade struct {
	PayNo, TransactionID, Currency, State string
	PaidMinor                             int64
}

type Service struct {
	db      *gorm.DB
	options Options
}

func New(db *gorm.DB, options Options) (*Service, error) {
	if db == nil || options.ResolveCredentials == nil || len(options.Gateways) == 0 {
		return nil, ErrInvalid
	}
	if _, err := httpsURL(options.NotifyURL); err != nil {
		return nil, fmt.Errorf("notify URL: %w", err)
	}
	if options.ReturnURL != "" {
		if _, err := httpsURL(options.ReturnURL); err != nil {
			return nil, fmt.Errorf("return URL: %w", err)
		}
	}
	if options.Logger == nil {
		options.Logger = slog.Default()
	}
	gateways := make(map[string]Gateway, len(options.Gateways))
	for name, gateway := range options.Gateways {
		gateways[name] = gateway
	}
	options.Gateways = gateways
	return &Service{db: db, options: options}, nil
}

type merchantMethod struct {
	Method
	MerchantID    int64
	Channel       string
	GatewayURL    string
	MerchantNo    string
	AppID         string
	CredentialRef string
	UpstreamType  string
}

func (s *Service) methods(db *gorm.DB, tenantID int64) *gorm.DB {
	return db.Table("payment_merchant_method AS opt").
		Joins("JOIN payment_merchant AS m ON m.id = opt.merchant_id").
		Where("opt.status = ? AND m.status = ?", "active", "active").
		Where("(m.owner_type = 'tenant' AND m.owner_id = ?)", tenantID)
}

func (s *Service) ListMethods(ctx context.Context, tenantID int64, currency string) ([]Method, error) {
	if tenantID <= 0 || currency == "" {
		return nil, ErrInvalid
	}
	methods := make([]Method, 0)
	err := s.methods(s.db.WithContext(ctx), tenantID).
		Select("opt.payment_key, opt.display_name, opt.currency, opt.amount_scale").
		Where("opt.currency = ? AND m.channel IN ?", currency, slices.Collect(maps.Keys(s.options.Gateways))).Order("opt.payment_key").Scan(&methods).Error
	return methods, err
}

type intent struct {
	ID            int64
	TenantID      int64
	PayNo         string
	OrderType     string
	OrderNo       string
	RequestKey    string
	PaymentKey    string
	MerchantID    int64
	Channel       string
	UpstreamType  string
	GatewayURL    string
	MerchantNo    string
	AppID         string
	CredentialRef string
	Subject       string
	NotifyURL     string
	ReturnURL     string
	AmountMinor   int64
	Currency      string
	AmountScale   uint8
	State         string
	ExpiresAt     time.Time
}

func (i intent) public() Payment {
	return Payment{PayNo: i.PayNo, PaymentKey: i.PaymentKey, Currency: i.Currency,
		AmountMinor: i.AmountMinor, State: i.State, ExpiresAt: i.ExpiresAt}
}

func (i intent) gatewayOrder() GatewayOrder {
	return GatewayOrder{PayNo: i.PayNo, GatewayURL: i.GatewayURL, MerchantNo: i.MerchantNo,
		AppID: i.AppID, UpstreamType: i.UpstreamType, Subject: i.Subject, NotifyURL: i.NotifyURL,
		ReturnURL: i.ReturnURL, Currency: i.Currency, AmountMinor: i.AmountMinor, AmountScale: i.AmountScale}
}

func (s *Service) CreatePayment(ctx context.Context, in CreateRequest) (Payment, error) {
	if in.TenantID <= 0 || in.AmountMinor <= 0 || !identifier.MatchString(in.RequestKey) ||
		!identifier.MatchString(in.PaymentKey) || !identifier.MatchString(in.OrderNo) ||
		!identifier.MatchString(in.OrderType) || len(in.OrderType) > 24 ||
		strings.TrimSpace(in.Subject) == "" || len(in.Subject) > 128 {
		return Payment{}, ErrInvalid
	}
	db := s.db.WithContext(ctx)
	var order intent
	lookup := db.Table("payment_intent").Where("tenant_id = ? AND request_key = ?", in.TenantID, in.RequestKey).Session(&gorm.Session{})
	err := lookup.Take(&order).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		var method merchantMethod
		err = s.methods(db, in.TenantID).Select("opt.*, m.channel, m.gateway_url, m.merchant_no, m.app_id, m.credential_ref").
			Where("opt.payment_key = ? AND opt.currency = ?", in.PaymentKey, in.Currency).Take(&method).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return Payment{}, ErrUnavailable
		}
		if err != nil {
			return Payment{}, err
		}
		if s.options.Gateways[method.Channel] == nil {
			return Payment{}, ErrUnavailable
		}
		order = intent{TenantID: in.TenantID, PayNo: rand.Text(), OrderType: in.OrderType, OrderNo: in.OrderNo,
			RequestKey: in.RequestKey, PaymentKey: in.PaymentKey, MerchantID: method.MerchantID,
			Channel: method.Channel, UpstreamType: method.UpstreamType, GatewayURL: method.GatewayURL,
			MerchantNo: method.MerchantNo, AppID: method.AppID, CredentialRef: method.CredentialRef,
			Subject: in.Subject, NotifyURL: s.options.NotifyURL, ReturnURL: s.options.ReturnURL,
			AmountMinor: in.AmountMinor, Currency: in.Currency, AmountScale: method.AmountScale,
			State: Pending, ExpiresAt: time.Now().UTC().Add(30 * time.Minute)}
		if err := db.Table("payment_intent").Clauses(clause.OnConflict{DoNothing: true}).Create(&order).Error; err != nil {
			return Payment{}, err
		}
		// A concurrent retry may already have created the intent.
		order = intent{}
		err = lookup.Take(&order).Error
	}
	if err != nil {
		return Payment{}, err
	}
	if order.OrderNo != in.OrderNo || order.OrderType != in.OrderType || order.PaymentKey != in.PaymentKey ||
		order.AmountMinor != in.AmountMinor || order.Currency != in.Currency || order.Subject != in.Subject {
		return Payment{}, ErrConflict
	}
	result := order.public()
	if order.State != Pending {
		return result, nil
	}
	if !time.Now().Before(order.ExpiresAt) {
		return Payment{}, ErrUnavailable
	}
	gateway, credentials, err := s.gateway(ctx, order)
	if err != nil {
		return Payment{}, err
	}
	result.CheckoutURL, err = gateway.Checkout(ctx, order.gatewayOrder(), credentials)
	return result, err
}

func (s *Service) gateway(ctx context.Context, order intent) (Gateway, Credentials, error) {
	gateway := s.options.Gateways[order.Channel]
	if gateway == nil || order.CredentialRef == "" {
		return nil, Credentials{}, ErrUnavailable
	}
	credentials, err := s.options.ResolveCredentials(ctx, order.CredentialRef)
	if err != nil {
		s.options.Logger.WarnContext(ctx, "payment_credentials_unavailable", "pay_no", order.PayNo, "merchant_id", order.MerchantID)
		return nil, Credentials{}, ErrUnavailable
	}
	return gateway, credentials, nil
}

// httpsURL requires https, except plain http to a loopback host for local
// development and tests. Credentials must never travel to a remote http URL.
func httpsURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, ErrInvalid
	}
	if u.Scheme == "https" {
		return u, nil
	}
	if u.Scheme == "http" && isLoopbackHost(u.Hostname()) {
		return u, nil
	}
	return nil, ErrInvalid
}

func isLoopbackHost(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

// ValidateGatewayURL checks a merchant gateway_url at save time: empty is
// allowed (gateway default), otherwise https (loopback http excepted).
func ValidateGatewayURL(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	_, err := httpsURL(raw)
	return err
}
