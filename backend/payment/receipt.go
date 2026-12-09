package payment

import (
	"context"
	"errors"
	"net/url"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *Service) GetPayment(ctx context.Context, tenantID int64, payNo string, refresh bool) (Payment, error) {
	if tenantID <= 0 || !identifier.MatchString(payNo) {
		return Payment{}, ErrInvalid
	}
	var order intent
	db := s.db.WithContext(ctx)
	err := db.Table("payment_intent").Where("tenant_id = ? AND pay_no = ?", tenantID, payNo).Take(&order).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Payment{}, ErrNotFound
	}
	if err != nil || !refresh || order.State == Paid {
		return order.public(), err
	}
	gateway, credentials, err := s.gateway(ctx, order)
	if err != nil {
		return order.public(), err
	}
	trade, err := gateway.Query(ctx, order.gatewayOrder(), credentials)
	if err != nil {
		return order.public(), err
	}
	if err := s.acceptTrade(ctx, order, trade); err != nil {
		return order.public(), err
	}
	return s.GetPayment(ctx, tenantID, payNo, false)
}

// HandleNotify accepts a gateway form parsed from one source, either the POST body or the GET query.
func (s *Service) HandleNotify(ctx context.Context, form url.Values) error {
	return s.HandleNotifyForTenant(ctx, 0, form)
}

// HandleNotifyForTenant additionally requires the payment intent to belong
// to tenantID (the domain tenant the callback arrived on). tenantID 0 means
// the platform host, where the intent itself identifies the tenant.
func (s *Service) HandleNotifyForTenant(ctx context.Context, tenantID int64, form url.Values) error {
	payNo := form.Get("out_trade_no")
	if payNo == "" && form.Get("body") != "" {
		// WeChat APIv3 notifications carry no plaintext order number: the
		// out_trade_no is inside the encrypted resource. Resolve it by
		// trying each active WeChat merchant credential to decrypt (the
		// AES-GCM tag makes a wrong key fail), then run the normal
		// signature verification against that order below. The peeked
		// value alone never fulfills anything.
		resolved, err := s.peekWeChatOutTradeNo(ctx, tenantID, []byte(form.Get("body")))
		if err != nil {
			return err
		}
		payNo = resolved
		form.Set("out_trade_no", payNo)
	}
	if !identifier.MatchString(payNo) || len(form["out_trade_no"]) != 1 {
		return ErrUnverified
	}
	var order intent
	query := s.db.WithContext(ctx).Table("payment_intent").Where("pay_no = ?", payNo)
	if tenantID > 0 {
		query = query.Where("tenant_id = ?", tenantID)
	}
	err := query.Take(&order).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrUnverified
	}
	if err != nil {
		return err
	}
	gateway, credentials, err := s.gateway(ctx, order)
	if err != nil {
		return err
	}
	trade, err := gateway.Verify(ctx, order.gatewayOrder(), credentials, form)
	if err != nil {
		return err
	}
	return s.acceptTrade(ctx, order, trade)
}

type receipt struct {
	ID            int64
	TenantID      int64
	Channel       string
	MerchantID    int64
	IntentID      int64
	TransactionID string
	PaidMinor     int64
	Currency      string
	PaidAt        time.Time
	State         string
	DeliveredAt   *time.Time
}

func (s *Service) acceptTrade(ctx context.Context, order intent, trade Trade) error {
	if trade.PayNo != order.PayNo {
		return ErrUnverified
	}
	db := s.db.WithContext(ctx)
	switch trade.State {
	case Pending:
		return nil
	case Closed:
		return db.Table("payment_intent").Where("id = ? AND state = ?", order.ID, Pending).Update("state", Closed).Error
	case Paid:
		if trade.TransactionID == "" || len(trade.TransactionID) > 128 ||
			trade.Currency != order.Currency || trade.PaidMinor != order.AmountMinor {
			return ErrUnverified
		}
	default:
		return ErrUnverified
	}

	var saved receipt
	if err := db.Transaction(func(tx *gorm.DB) error {
		var locked intent
		if err := tx.Table("payment_intent").Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", order.ID).Take(&locked).Error; err != nil {
			return err
		}
		key := tx.Table("payment_receipt").Where("merchant_id = ? AND transaction_id = ?", order.MerchantID, trade.TransactionID)
		err := key.Take(&saved).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			saved = receipt{TenantID: order.TenantID, Channel: order.Channel, MerchantID: order.MerchantID,
				IntentID: order.ID, TransactionID: trade.TransactionID, PaidMinor: trade.PaidMinor,
				Currency: trade.Currency, PaidAt: time.Now().UTC(), State: "confirmed"}
			if err := tx.Table("payment_receipt").Create(&saved).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if saved.IntentID != order.ID || saved.PaidMinor != trade.PaidMinor || saved.Currency != trade.Currency {
			return ErrConflict
		}
		return tx.Table("payment_intent").Where("id = ?", order.ID).Update("state", Paid).Error
	}); err != nil {
		return err
	}
	s.options.Logger.InfoContext(ctx, "payment_confirmed", "pay_no", order.PayNo, "receipt_id", saved.ID)
	if saved.DeliveredAt != nil {
		return nil
	}
	return s.deliver(ctx, PaidReceipt{ID: saved.ID, TenantID: order.TenantID, OrderType: order.OrderType,
		OrderNo: order.OrderNo, PayNo: order.PayNo, TransactionID: saved.TransactionID,
		Currency: saved.Currency, PaidMinor: saved.PaidMinor, AmountScale: order.AmountScale})
}

// RetryDelivery retries persisted receipts. OnPaid must be idempotent by business order.
func (s *Service) RetryDelivery(ctx context.Context, limit int) error {
	if limit < 1 || limit > 100 || s.options.OnPaid == nil {
		return ErrInvalid
	}
	var pending []PaidReceipt
	err := s.db.WithContext(ctx).Table("payment_receipt AS r").
		Select("r.id, r.tenant_id, r.transaction_id, r.currency, r.paid_minor, i.order_type, i.order_no, i.pay_no, i.amount_scale").
		Joins("JOIN payment_intent AS i ON i.id = r.intent_id").
		Where("r.delivered_at IS NULL AND r.state = ? AND i.payment_key <> ''", "confirmed").Order("r.id").Limit(limit).Scan(&pending).Error
	if err != nil {
		return err
	}
	for _, item := range pending {
		err = errors.Join(err, s.deliver(ctx, item))
	}
	return err
}

func (s *Service) deliver(ctx context.Context, item PaidReceipt) error {
	if s.options.OnPaid == nil {
		return nil
	}
	if err := s.options.OnPaid(ctx, item); err != nil {
		s.options.Logger.WarnContext(ctx, "payment_delivery_pending", "receipt_id", item.ID)
		return err
	}
	return s.db.WithContext(ctx).Table("payment_receipt").Where("id = ? AND delivered_at IS NULL", item.ID).
		Update("delivered_at", time.Now().UTC()).Error
}

// peekWeChatOutTradeNo finds which order an encrypted WeChat notification
// claims to be about, by decrypting with each candidate merchant APIv3 key.
func (s *Service) peekWeChatOutTradeNo(ctx context.Context, tenantID int64, body []byte) (string, error) {
	query := s.db.WithContext(ctx).Table("payment_merchant").
		Select("DISTINCT credential_ref").
		Where("channel = 'wechat' AND status = 'active' AND credential_ref <> ''")
	if tenantID > 0 {
		query = query.Where("owner_type = 'tenant' AND owner_id = ?", tenantID)
	}
	var refs []string
	if err := query.Scan(&refs).Error; err != nil {
		return "", err
	}
	for _, ref := range refs {
		credentials, err := s.options.ResolveCredentials(ctx, ref)
		if err != nil {
			continue
		}
		if payNo, err := PeekWeChatNotificationOutTradeNo(credentials.Secret, body); err == nil {
			return payNo, nil
		}
	}
	return "", ErrUnverified
}
