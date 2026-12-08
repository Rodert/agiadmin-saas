//go:build integration

package payment

import (
	"context"
	"errors"
	"net/url"
	"sync"
	"testing"

	"agiadmin/backend/internal/config"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestExplicitPaymentKeyAndReceiptRecovery(t *testing.T) {
	cfg, err := config.IntegrationDatabase()
	if err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(mysql.Open(cfg.FormatDSN()))
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if err := db.Exec(query, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	const tenantID = 9821
	exec(`INSERT INTO payment_merchant (id,owner_type,owner_id,channel,merchant_no,gateway_url,credential_ref)
VALUES (9821,'tenant',9821,'epay','1001','https://a.example.test','a-v1'),
(9822,'tenant',9821,'epay','1001','https://b.example.test','b-v1'),
(9823,'tenant',9822,'epay','1001','https://c.example.test','a-v1')`)
	exec(`INSERT INTO payment_merchant_method (payment_key,merchant_id,display_name,upstream_type)
VALUES ('qa-epay-a-alipay',9821,'A Alipay','alipay'),('qa-epay-b-alipay',9822,'B Alipay','alipay'),
('qa-epay-b-wxpay',9822,'B WeChat','wxpay'),('qa-epay-c-alipay',9823,'C Alipay','alipay')`)
	t.Cleanup(func() {
		exec("DELETE FROM payment_receipt WHERE merchant_id IN (9821,9822,9823)")
		exec("DELETE FROM payment_intent WHERE merchant_id IN (9821,9822,9823)")
		exec("DELETE FROM payment_merchant_method WHERE merchant_id IN (9821,9822,9823)")
		exec("DELETE FROM payment_merchant WHERE id IN (9821,9822,9823)")
	})

	deliveryErr := errors.New("temporary fulfillment error")
	deliveries := 0
	service, err := New(db, Options{
		NotifyURL: "https://platform.example.test/payment/notify",
		Gateways:  map[string]Gateway{"epay": EasyPay{}},
		ResolveCredentials: func(_ context.Context, ref string) (Credentials, error) {
			return Credentials{Secret: ref}, nil
		},
		OnPaid: func(_ context.Context, result PaidReceipt) error {
			deliveries++
			if result.TenantID != tenantID || result.OrderNo != "sub-1" || result.PaidMinor != 1234 {
				t.Fatalf("unexpected receipt: %+v", result)
			}
			if deliveries == 1 {
				return deliveryErr
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	methods, err := service.ListMethods(t.Context(), tenantID, "CNY")
	if err != nil || len(methods) != 3 {
		t.Fatalf("methods=%+v err=%v", methods, err)
	}
	in := CreateRequest{TenantID: tenantID, OrderType: "recharge", OrderNo: "sub-1", RequestKey: "attempt1",
		PaymentKey: "qa-epay-b-alipay", Currency: "CNY", AmountMinor: 1234, Subject: "Top up"}
	wrongTenant := in
	wrongTenant.PaymentKey = "qa-epay-c-alipay"
	if _, err := service.CreatePayment(t.Context(), wrongTenant); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("cross-tenant option returned %v", err)
	}
	type attempt struct {
		Payment
		err error
	}
	results := make(chan attempt, 2)
	var clients sync.WaitGroup
	for range 2 {
		clients.Go(func() {
			payment, err := service.CreatePayment(t.Context(), in)
			results <- attempt{payment, err}
		})
	}
	clients.Wait()
	first, retry := <-results, <-results
	checkout, parseErr := url.Parse(first.CheckoutURL)
	if first.err != nil || retry.err != nil || parseErr != nil || checkout.Host != "b.example.test" || retry.PayNo != first.PayNo {
		t.Fatalf("initial=%+v retry=%+v parse=%v", first, retry, parseErr)
	}
	in.PaymentKey = "qa-epay-a-alipay"
	if _, err := service.CreatePayment(t.Context(), in); !errors.Is(err, ErrConflict) {
		t.Fatalf("swapped key returned %v", err)
	}
	exec("UPDATE payment_merchant SET gateway_url='https://b-new.example.test', credential_ref='b-v2' WHERE id=9822")
	exec("UPDATE payment_merchant_method SET status='disabled' WHERE payment_key='qa-epay-b-alipay'")
	in.PaymentKey, in.RequestKey = "qa-epay-b-alipay", "attempt2"
	if _, err := service.CreatePayment(t.Context(), in); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("disabled key returned %v", err)
	}
	if _, err := service.GetPayment(t.Context(), 9822, first.PayNo, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-tenant status returned %v", err)
	}
	order := GatewayOrder{MerchantNo: "1001", PayNo: first.PayNo, UpstreamType: "alipay"}
	if err := service.HandleNotify(t.Context(), easyPayNotification(order, "txn-1", "12.34", "a-v1")); !errors.Is(err, ErrUnverified) {
		t.Fatalf("wrong gateway signature returned %v", err)
	}
	if err := service.HandleNotify(t.Context(), easyPayNotification(order, "txn-1", "12.35", "b-v1")); !errors.Is(err, ErrUnverified) {
		t.Fatalf("incorrect amount returned %v", err)
	}
	form := easyPayNotification(order, "txn-1", "12.34", "b-v1")
	if err := service.HandleNotify(t.Context(), form); !errors.Is(err, deliveryErr) {
		t.Fatalf("delivery failure returned %v", err)
	}
	paid, err := service.GetPayment(t.Context(), tenantID, first.PayNo, false)
	if err != nil || paid.State != Paid {
		t.Fatalf("verified payment=%+v err=%v", paid, err)
	}
	if err := service.RetryDelivery(t.Context(), 10); err != nil {
		t.Fatal(err)
	}
	if err := service.HandleNotify(t.Context(), form); err != nil || deliveries != 2 {
		t.Fatalf("duplicate notification delivered again: %d, err=%v", deliveries, err)
	}
	var count int64
	if err := db.Table("payment_receipt").Where("merchant_id=9822").Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("receipt count=%d err=%v", count, err)
	}
}
