package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"agiadmin/backend/internal/billing"
	"agiadmin/backend/internal/identity"
	"agiadmin/backend/internal/modelhub"
	"agiadmin/backend/payment"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func randNo(prefix string) string {
	var b [12]byte
	rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}
func hashText(s string) []byte { h := sha256.Sum256([]byte(s)); return h[:] }

func (s *server) paymentService() (*payment.Service, error) {
	notify := os.Getenv("PAYMENT_NOTIFY_URL")
	if notify == "" {
		notify = "https://" + s.cfg.PlatformHost + "/v1/payment/notify"
	}
	return payment.New(s.db, payment.Options{
		NotifyURL: notify, ReturnURL: os.Getenv("PAYMENT_RETURN_URL"),
		Gateways: map[string]payment.Gateway{"alipay": payment.Alipay{}, "epay": payment.EasyPay{}, "wechat": payment.WeChat{}},
		ResolveCredentials: func(_ context.Context, ref string) (payment.Credentials, error) {
			envName, ok := paymentCredentialEnv(ref)
			if !ok {
				return payment.Credentials{}, errors.New("invalid credential_ref")
			}
			raw := os.Getenv(envName)
			if raw == "" {
				return payment.Credentials{}, errors.New("credential env missing")
			}
			var c payment.Credentials
			if json.Unmarshal([]byte(raw), &c) == nil && (c.Secret != "" || c.PrivateKey != "") {
				return c, nil
			}
			return payment.Credentials{Secret: raw}, nil
		},
		OnPaid: s.fulfillPaid, Logger: s.log,
	})
}

// paymentCredentialEnv maps a stored credential_ref to the only env names
// it may read: PAYMENT_CREDENTIAL_<NAME>. A bare name gets the prefix; a
// ref already carrying the prefix is used as-is. Anything else (paths,
// lowercase tricks, other env names) is rejected, so a merchant row can
// never point at an arbitrary process environment variable.
var credentialRefPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

func paymentCredentialEnv(ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	if !credentialRefPattern.MatchString(ref) {
		return "", false
	}
	name := strings.ToUpper(strings.ReplaceAll(ref, "-", "_"))
	if strings.HasPrefix(name, "PAYMENT_CREDENTIAL_") {
		if len(name) == len("PAYMENT_CREDENTIAL_") {
			return "", false
		}
		return name, true
	}
	return "PAYMENT_CREDENTIAL_" + name, true
}

func validCredentialRef(ref string) bool {
	_, ok := paymentCredentialEnv(ref)
	return ok
}

func (s *server) commerceRoutes(mux routeRegistrar) {
	mux.HandleFunc("GET /v1/models", s.listModels)
	mux.HandleFunc("GET /v1/recharge/packages", s.listPackages)
	mux.HandleFunc("GET /v1/membership/plans", s.listPlans)
	mux.HandleFunc("GET /v1/payment/methods", s.paymentMethods)
	mux.HandleFunc("POST /v1/recharge/orders", s.createRechargeOrder)
	mux.HandleFunc("POST /v1/membership/orders", s.createMembershipOrder)
	mux.HandleFunc("GET /v1/orders", s.listOrders)
	mux.HandleFunc("POST /v1/redemption/redeem", s.redeemCode)
	mux.HandleFunc("GET /v1/api-keys", s.listAPIKeys)
	mux.HandleFunc("POST /v1/api-keys", s.createAPIKey)
	mux.HandleFunc("DELETE /v1/api-keys/{id}", s.deleteAPIKey)
	mux.HandleFunc("GET /v1/distribution", s.distributionInfo)
	mux.HandleFunc("POST /v1/distribution/withdrawals", s.createWithdrawal)
	mux.HandleFunc("GET /v1/storage", s.storageInfo)
	mux.HandleFunc("POST /v1/chat/completions", s.chatCompletions)
	mux.HandleFunc("GET /v1/chat/conversations", s.listConversations)
	mux.HandleFunc("POST /v1/payment/notify", s.paymentNotify)
	mux.HandleFunc("GET /v1/payment/notify", s.paymentNotify)
	// Vendor protocol aliases; model vendor is checked in chat handler.
	mux.HandleFunc("POST /v1/messages", s.chatCompletions)
	mux.HandleFunc("POST /v1/responses", s.chatCompletions)
}

func (s *server) rows(w http.ResponseWriter, r *http.Request, query string, args ...any) {
	var out []map[string]any
	if err := s.db.WithContext(r.Context()).Raw(query, args...).Scan(&out).Error; err != nil {
		s.fail(w, r, err)
		return
	}
	if out == nil {
		out = []map[string]any{}
	}
	reply(w, 200, out)
}
func (s *server) listModels(w http.ResponseWriter, r *http.Request) {
	if _, _, err := s.currentOrAPIKey(r); err != nil {
		s.fail(w, r, err)
		return
	}
	models, err := modelhub.ListAvailableModels(r.Context(), s.db)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, 200, models)
}
func (s *server) listPackages(w http.ResponseWriter, r *http.Request) {
	s.rows(w, r, `SELECT id,package_code,price_minor,grant_points,status FROM recharge_package WHERE tenant_id=? AND status='active' ORDER BY price_minor`, site(r).ID)
}
func (s *server) listPlans(w http.ResponseWriter, r *http.Request) {
	s.rows(w, r, `SELECT id,plan_code,name,sale_price_minor,duration_days,is_default,status FROM membership_plan WHERE tenant_id=? AND status='active' ORDER BY sale_price_minor`, site(r).ID)
}
func (s *server) paymentMethods(w http.ResponseWriter, r *http.Request) {
	// Tenant self-collection only: never expose platform merchants.
	s.rows(w, r, `SELECT opt.payment_key,opt.display_name,opt.currency,opt.amount_scale,m.channel FROM payment_merchant_method opt JOIN payment_merchant m ON m.id=opt.merchant_id WHERE opt.status='active' AND m.status='active' AND m.owner_type='tenant' AND m.owner_id=? ORDER BY opt.payment_key`, site(r).ID)
}

type orderInput struct {
	PackageID  int64  `json:"package_id"`
	PlanID     int64  `json:"plan_id"`
	PaymentKey string `json:"payment_key"`
	Currency   string `json:"currency"`
}

func (s *server) createRechargeOrder(w http.ResponseWriter, r *http.Request) {
	user, _, err := s.current(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in orderInput
	if !s.decode(w, r, &in) {
		return
	}
	if in.Currency == "" {
		in.Currency = "CNY"
	}
	var pkg struct {
		ID          int64
		PriceMinor  int64
		GrantPoints string
	}
	if err := s.db.WithContext(r.Context()).Table("recharge_package").Where("tenant_id=? AND id=? AND status='active'", user.TenantID, in.PackageID).Take(&pkg).Error; err != nil {
		s.fail(w, r, err)
		return
	}
	orderNo := randNo("recharge")
	snap, _ := json.Marshal(pkg)
	if err := s.db.WithContext(r.Context()).Exec(`INSERT INTO recharge_order (tenant_id,user_id,order_no,package_id,price_snapshot,grant_points,settlement_snapshot,amount_minor,state) VALUES (?,?,?,?,?,?,JSON_OBJECT('collect_mode','tenant'),?,'pending')`, user.TenantID, user.ID, orderNo, pkg.ID, snap, pkg.GrantPoints, pkg.PriceMinor).Error; err != nil {
		s.fail(w, r, err)
		return
	}
	s.checkout(w, r, user.TenantID, "recharge", orderNo, in, pkg.PriceMinor, "积分充值")
}
func (s *server) createMembershipOrder(w http.ResponseWriter, r *http.Request) {
	user, _, err := s.current(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in orderInput
	if !s.decode(w, r, &in) {
		return
	}
	if in.Currency == "" {
		in.Currency = "CNY"
	}
	var plan struct {
		ID             int64
		SalePriceMinor int64
		DurationDays   *int
	}
	if err := s.db.WithContext(r.Context()).Table("membership_plan").Where("tenant_id=? AND id=? AND status='active'", user.TenantID, in.PlanID).Take(&plan).Error; err != nil {
		s.fail(w, r, err)
		return
	}
	if plan.SalePriceMinor < 0 {
		s.fail(w, r, billing.ErrInput)
		return
	}
	orderNo := randNo("member")
	snap, _ := json.Marshal(plan)
	if err := s.db.WithContext(r.Context()).Exec(`INSERT INTO membership_order (tenant_id,user_id,order_no,plan_id,amount_minor,entitlement_snapshot,settlement_snapshot,state) VALUES (?,?,?,?,?,?,JSON_OBJECT('collect_mode','tenant'),'pending')`, user.TenantID, user.ID, orderNo, plan.ID, plan.SalePriceMinor, snap).Error; err != nil {
		s.fail(w, r, err)
		return
	}
	if plan.SalePriceMinor == 0 {
		if err := s.fulfillPaid(r.Context(), payment.PaidReceipt{TenantID: user.TenantID, OrderType: "membership", OrderNo: orderNo}); err != nil {
			s.fail(w, r, err)
			return
		}
		reply(w, 201, map[string]any{"order_no": orderNo, "state": "paid"})
		return
	}
	s.checkout(w, r, user.TenantID, "membership", orderNo, in, plan.SalePriceMinor, "会员购买")
}
func (s *server) checkout(w http.ResponseWriter, r *http.Request, tenantID int64, typ, orderNo string, in orderInput, amount int64, subject string) {
	if in.PaymentKey == "" {
		reply(w, 201, map[string]any{"order_no": orderNo, "state": "pending", "amount_minor": amount})
		return
	}
	svc, err := s.paymentService()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	pay, err := svc.CreatePayment(r.Context(), payment.CreateRequest{TenantID: tenantID, OrderType: typ, OrderNo: orderNo, RequestKey: orderNo, PaymentKey: in.PaymentKey, Currency: in.Currency, AmountMinor: amount, Subject: subject})
	if err != nil {
		reply(w, 502, map[string]any{"error": "payment_unavailable", "order_no": orderNo})
		return
	}
	reply(w, 201, map[string]any{"order_no": orderNo, "pay_no": pay.PayNo, "checkout_url": pay.CheckoutURL, "state": pay.State, "amount_minor": amount})
}
func (s *server) listOrders(w http.ResponseWriter, r *http.Request) {
	user, _, err := s.current(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.rows(w, r, `SELECT order_no,'recharge' AS order_type,amount_minor,state,created_at FROM recharge_order WHERE tenant_id=? AND user_id=? UNION ALL SELECT order_no,'membership',amount_minor,state,created_at FROM membership_order WHERE tenant_id=? AND user_id=? ORDER BY created_at DESC LIMIT 100`, user.TenantID, user.ID, user.TenantID, user.ID)
}

// paymentNotify runs on a tenant domain: the payment intent's tenant must
// match the domain tenant, otherwise the callback is rejected.
func (s *server) paymentNotify(w http.ResponseWriter, r *http.Request) {
	s.paymentNotifyForTenant(w, r, site(r).ID)
}

// paymentNotifyPlatform runs on the platform host (the configured notify
// URL); the tenant comes from the verified payment intent itself.
func (s *server) paymentNotifyPlatform(w http.ResponseWriter, r *http.Request) {
	s.paymentNotifyForTenant(w, r, 0)
}

func (s *server) paymentNotifyForTenant(w http.ResponseWriter, r *http.Request, tenantID int64) {
	// WeChat APIv3 sends a JSON body plus Wechatpay-* headers. Pack them
	// into the exact form keys payment.WeChat.Verify expects
	// (wechatpay_timestamp/nonce/signature/serial + body); there is no
	// plaintext out_trade_no, the payment service resolves it from the
	// encrypted resource. WeChat also expects a JSON ack.
	if r.Header.Get("Wechatpay-Signature") != "" {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
		if err != nil {
			wechatAck(w, false)
			return
		}
		form := url.Values{
			"wechatpay_timestamp": {r.Header.Get("Wechatpay-Timestamp")},
			"wechatpay_nonce":     {r.Header.Get("Wechatpay-Nonce")},
			"wechatpay_signature": {r.Header.Get("Wechatpay-Signature")},
			"wechatpay_serial":    {r.Header.Get("Wechatpay-Serial")},
			"body":                {string(body)},
		}
		svc, err := s.paymentService()
		if err != nil {
			wechatAck(w, false)
			return
		}
		if err := svc.HandleNotifyForTenant(r.Context(), tenantID, form); err != nil {
			s.log.Warn("payment_notify_failed", "error", err)
			wechatAck(w, false)
			return
		}
		wechatAck(w, true)
		return
	}
	if err := r.ParseForm(); err != nil {
		w.WriteHeader(400)
		return
	}
	svc, err := s.paymentService()
	if err != nil {
		w.WriteHeader(500)
		return
	}
	if err := svc.HandleNotifyForTenant(r.Context(), tenantID, r.Form); err != nil {
		s.log.Warn("payment_notify_failed", "error", err)
		w.WriteHeader(400)
		fmt.Fprint(w, "fail")
		return
	}
	fmt.Fprint(w, "success")
}

func wechatAck(w http.ResponseWriter, ok bool) {
	w.Header().Set("Content-Type", "application/json")
	if ok {
		fmt.Fprint(w, `{"code":"SUCCESS","message":"成功"}`)
		return
	}
	w.WriteHeader(http.StatusBadRequest)
	fmt.Fprint(w, `{"code":"FAIL","message":"失败"}`)
}

// fulfillPaid is idempotent by order state and point_log source uniqueness.
func (s *server) fulfillPaid(ctx context.Context, receipt payment.PaidReceipt) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if receipt.OrderType == "recharge" {
			var o struct {
				ID, UserID, AmountMinor int64
				GrantPoints, State      string
			}
			if err := tx.Table("recharge_order").Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id=? AND order_no=?", receipt.TenantID, receipt.OrderNo).Take(&o).Error; err != nil {
				return err
			}
			if o.State == "paid" {
				return nil
			}
			if err := creditUserPoints(tx, receipt.TenantID, o.UserID, o.GrantPoints, "recharge", receipt.OrderNo, "充值到账"); err != nil {
				return err
			}
			if err := tx.Exec(`UPDATE recharge_order SET state='paid',receipt_id=? WHERE id=?`, nullableID(receipt.ID), o.ID).Error; err != nil {
				return err
			}
			return s.recordCommission(tx, receipt, o.UserID, o.AmountMinor)
		}
		if receipt.OrderType == "membership" {
			var o struct {
				ID, UserID, PlanID, AmountMinor int64
				State                           string
				DurationDays                    *int
				EntitlementSnapshot             []byte
			}
			if err := tx.Table("membership_order o").Clauses(clause.Locking{Strength: "UPDATE"}).Select("o.id,o.user_id,o.plan_id,o.amount_minor,o.state,o.entitlement_snapshot,p.duration_days").Joins("JOIN membership_plan p ON p.tenant_id=o.tenant_id AND p.id=o.plan_id").Where("o.tenant_id=? AND o.order_no=?", receipt.TenantID, receipt.OrderNo).Take(&o).Error; err != nil {
				return err
			}
			// The order-time snapshot wins over later plan edits.
			var snap map[string]json.RawMessage
			if json.Unmarshal(o.EntitlementSnapshot, &snap) == nil {
				if raw, ok := snap["DurationDays"]; ok {
					var days *int
					if json.Unmarshal(raw, &days) == nil {
						o.DurationDays = days
					}
				}
			}
			if o.State == "paid" {
				return nil
			}
			// Renewal stacks on the latest still-active expiry for the
			// same plan instead of restarting from now; an existing
			// permanent membership stays permanent.
			var ends any
			if o.DurationDays != nil {
				base := time.Now().UTC()
				var current struct {
					EndsAt    *time.Time
					Permanent int64
				}
				if err := tx.Raw(`SELECT MAX(ends_at) AS ends_at,COALESCE(SUM(ends_at IS NULL),0) AS permanent FROM user_membership WHERE tenant_id=? AND user_id=? AND plan_id=? AND state='active' AND (ends_at IS NULL OR ends_at>UTC_TIMESTAMP(6)) FOR UPDATE`, receipt.TenantID, o.UserID, o.PlanID).Scan(&current).Error; err != nil {
					return err
				}
				if current.Permanent > 0 {
					ends = nil // already permanent
				} else {
					if current.EndsAt != nil && current.EndsAt.After(base) {
						base = *current.EndsAt
					}
					ends = base.AddDate(0, 0, *o.DurationDays)
				}
			}
			if err := tx.Exec(`INSERT INTO user_membership (tenant_id,user_id,plan_id,source_type,source_no,starts_at,ends_at,state) VALUES (?,?,?,'order',?,UTC_TIMESTAMP(6),?,'active') ON DUPLICATE KEY UPDATE state='active',ends_at=VALUES(ends_at)`, receipt.TenantID, o.UserID, o.PlanID, receipt.OrderNo, ends).Error; err != nil {
				return err
			}
			if err := tx.Exec(`UPDATE membership_order SET state='paid',receipt_id=? WHERE id=?`, nullableID(receipt.ID), o.ID).Error; err != nil {
				return err
			}
			return s.recordCommission(tx, receipt, o.UserID, o.AmountMinor)
		}
		return errors.New("unknown order type")
	})
}
func nullableID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

func creditUserPoints(tx *gorm.DB, tenantID, userID int64, points, source, sourceNo, reason string) error {
	var u struct{ Available, Frozen string }
	if err := tx.Table("user").Clauses(clause.Locking{Strength: "UPDATE"}).Select("available_points AS available,frozen_points AS frozen").Where("tenant_id=? AND id=?", tenantID, userID).Take(&u).Error; err != nil {
		return err
	}
	after := addDecimal(u.Available, points)
	if err := tx.Exec(`INSERT INTO point_log (tenant_id,account_type,account_id,source_type,source_no,entry_type,available_before,available_delta,available_after,frozen_before,frozen_delta,frozen_after,actor_type,reason) VALUES (?,'user',?,?,?,?,?,?,?,?,0,?,'system',?)`, tenantID, userID, source, sourceNo, "credit", u.Available, points, after, u.Frozen, u.Frozen, reason).Error; err != nil {
		return err
	}
	return tx.Exec(`UPDATE user SET available_points=? WHERE tenant_id=? AND id=?`, after, tenantID, userID).Error
}
func addDecimal(a, b string) string {
	ra, ok1 := new(big.Rat).SetString(a)
	rb, ok2 := new(big.Rat).SetString(b)
	if !ok1 || !ok2 {
		return fmt.Sprintf("%.0f", parseDecimal(a)+parseDecimal(b))
	}
	return ra.Add(ra, rb).FloatString(0)
}
func parseDecimal(s string) float64 { var v float64; fmt.Sscanf(s, "%f", &v); return v }

func (s *server) recordCommission(tx *gorm.DB, receipt payment.PaidReceipt, buyerID, amountMinor int64) error {
	var cfg struct {
		Enabled                          bool
		Level1Bps, Level2Bps, SettleDays int
	}
	if err := tx.Table("distribution_config").Where("tenant_id=?", receipt.TenantID).Take(&cfg).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	if !cfg.Enabled || amountMinor <= 0 {
		return nil
	}
	var rel struct{ InviterUserID *int64 }
	_ = tx.Table("distribution_relation").Where("tenant_id=? AND user_id=?", receipt.TenantID, buyerID).Take(&rel).Error
	beneficiaries := []struct {
		id         *int64
		bps, level int
	}{{rel.InviterUserID, cfg.Level1Bps, 1}}
	if rel.InviterUserID != nil {
		var rel2 struct{ InviterUserID *int64 }
		_ = tx.Table("distribution_relation").Where("tenant_id=? AND user_id=?", receipt.TenantID, *rel.InviterUserID).Take(&rel2).Error
		beneficiaries = append(beneficiaries, struct {
			id         *int64
			bps, level int
		}{rel2.InviterUserID, cfg.Level2Bps, 2})
	}
	totalCommission := int64(0)
	seen := map[int64]bool{buyerID: true}
	for _, b := range beneficiaries {
		if b.id == nil || b.bps <= 0 || seen[*b.id] {
			continue
		}
		seen[*b.id] = true
		amt := (amountMinor*int64(b.bps) + 5000) / 10000 // half-up
		totalCommission += amt
		if err := tx.Exec(`INSERT INTO distribution_commission (tenant_id,order_type,order_no,buyer_user_id,beneficiary_user_id,level,base_minor,rate_bps,amount_minor,settle_at,status) VALUES (?,?,?,?,?,?,?,?,?,DATE_ADD(UTC_TIMESTAMP(6),INTERVAL ? DAY),'pending') ON DUPLICATE KEY UPDATE amount_minor=VALUES(amount_minor)`, receipt.TenantID, receipt.OrderType, receipt.OrderNo, buyerID, *b.id, b.level, amountMinor, b.bps, amt, cfg.SettleDays).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO distribution_account (tenant_id,user_id,pending) VALUES (?,?,?) ON DUPLICATE KEY UPDATE pending=pending+VALUES(pending)`, receipt.TenantID, *b.id, amt).Error; err != nil {
			return err
		}
	}
	// Channel fee is recorded in the overall bill; rate from sys_config, default 0.
	var feeBps int64
	_ = tx.Raw(`SELECT CAST(config_value AS UNSIGNED) FROM sys_config WHERE scope_type='tenant' AND scope_id=? AND config_key='channel_fee_bps'`, receipt.TenantID).Scan(&feeBps).Error
	fee := (amountMinor*feeBps + 5000) / 10000 // half-up
	return tx.Exec(`INSERT INTO tenant_settlement_entry (tenant_id,currency,source_type,source_no,action,gross_minor,fee_minor,commission_minor,net_minor) VALUES (?,'CNY',?,?,'collect',?,?,?,?) ON DUPLICATE KEY UPDATE gross_minor=VALUES(gross_minor),fee_minor=VALUES(fee_minor),commission_minor=VALUES(commission_minor),net_minor=VALUES(net_minor)`, receipt.TenantID, receipt.OrderType, receipt.OrderNo, amountMinor, fee, totalCommission, amountMinor-fee-totalCommission).Error
}

func (s *server) redeemCode(w http.ResponseWriter, r *http.Request) {
	user, _, err := s.current(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	err = s.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		var row struct {
			ID     int64
			Points string
			Status string
		}
		if err := tx.Table("redemption_code c").Clauses(clause.Locking{Strength: "UPDATE"}).Select("c.id,b.points,c.status").Joins("JOIN redemption_batch b ON b.tenant_id=c.tenant_id AND b.id=c.batch_id").Where("c.tenant_id=? AND c.code_hash=? AND b.status='active' AND (b.expires_at IS NULL OR b.expires_at>UTC_TIMESTAMP(6))", user.TenantID, hashText(strings.TrimSpace(in.Code))).Take(&row).Error; err != nil {
			return err
		}
		if row.Status != "unused" {
			return billing.ErrConflict
		}
		if err := creditUserPoints(tx, user.TenantID, user.ID, row.Points, "redemption", fmt.Sprint(row.ID), "兑换码兑换"); err != nil {
			return err
		}
		return tx.Exec(`UPDATE redemption_code SET status='redeemed',redeemed_user_id=?,redeemed_at=UTC_TIMESTAMP(6) WHERE id=?`, user.ID, row.ID).Error
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, 200, map[string]string{"status": "redeemed"})
}

func (s *server) listAPIKeys(w http.ResponseWriter, r *http.Request) {
	user, _, err := s.current(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.rows(w, r, `SELECT id,name,key_hint,scopes,quota_points,used_points,rate_limit_per_minute,status,last_used_at,expires_at,created_at FROM api_key WHERE tenant_id=? AND user_id=? ORDER BY id DESC`, user.TenantID, user.ID)
}
func (s *server) createAPIKey(w http.ResponseWriter, r *http.Request) {
	user, _, err := s.current(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in struct {
		Name        string   `json:"name"`
		Scopes      []string `json:"scopes"`
		QuotaPoints *string  `json:"quota_points"`
		RateLimit   int      `json:"rate_limit_per_minute"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	if in.Name == "" {
		in.Name = "default"
	}
	if len(in.Name) > 120 {
		s.fail(w, r, billing.ErrInput)
		return
	}
	if len(in.Scopes) == 0 {
		in.Scopes = []string{"chat", "image"}
	}
	scopesSeen := map[string]bool{}
	for _, scope := range in.Scopes {
		if scope != "chat" && scope != "image" && scope != "*" || scopesSeen[scope] {
			s.fail(w, r, billing.ErrInput)
			return
		}
		scopesSeen[scope] = true
	}
	if in.QuotaPoints != nil {
		quota := strings.TrimSpace(*in.QuotaPoints)
		if quota == "" || strings.HasPrefix(quota, "-") || parseDecimal(quota) < 0 ||
			fmt.Sprintf("%.0f", parseDecimal(quota)) != quota {
			s.fail(w, r, billing.ErrInput)
			return
		}
		in.QuotaPoints = &quota
	}
	if in.RateLimit < 0 || in.RateLimit > 10000 {
		s.fail(w, r, billing.ErrInput)
		return
	}
	if in.RateLimit == 0 {
		in.RateLimit = 60
	}
	raw := "sk-" + randNo("key")[4:]
	scopes, _ := json.Marshal(in.Scopes)
	if err := s.db.WithContext(r.Context()).Exec(`INSERT INTO api_key (tenant_id,user_id,name,key_hash,key_hint,scopes,quota_points,rate_limit_per_minute) VALUES (?,?,?,?,?,?,?,?)`, user.TenantID, user.ID, in.Name, hashText(raw), raw[:12]+"...", scopes, in.QuotaPoints, in.RateLimit).Error; err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, 201, map[string]any{"api_key": raw, "name": in.Name, "scopes": in.Scopes})
}
func (s *server) deleteAPIKey(w http.ResponseWriter, r *http.Request) {
	user, _, err := s.current(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.db.WithContext(r.Context()).Exec(`UPDATE api_key SET status='disabled' WHERE tenant_id=? AND user_id=? AND id=?`, user.TenantID, user.ID, r.PathValue("id")).Error; err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(204)
}

// apiKeyAuth carries the authenticated API key (zero for session tokens).
type apiKeyAuth struct {
	ID          int64
	QuotaPoints *string
	UsedPoints  string
}

// currentOrAPIKeyScope authenticates a session token or an API key. API keys
// must carry the requested scope (or "*") and stay within their points quota.
func (s *server) currentOrAPIKeyScope(r *http.Request, scope string) (identity.User, apiKeyAuth, error) {
	raw := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if strings.HasPrefix(raw, "sk-") || r.Header.Get("X-Api-Key") != "" {
		if r.Header.Get("X-Api-Key") != "" {
			raw = r.Header.Get("X-Api-Key")
		}
		var row struct {
			ID, TenantID, UserID int64
			Account              string
			Scopes               []byte
			QuotaPoints          *string
			UsedPoints           string
			RateLimitPerMinute   int
		}
		err := s.db.WithContext(r.Context()).Table("api_key k").Select("k.id,k.tenant_id,k.user_id,u.account,k.scopes,k.quota_points,k.used_points,k.rate_limit_per_minute").Joins("JOIN user u ON u.tenant_id=k.tenant_id AND u.id=k.user_id").Where("k.tenant_id=? AND k.key_hash=? AND k.status='active' AND u.status='active' AND (k.expires_at IS NULL OR k.expires_at>UTC_TIMESTAMP(6))", site(r).ID, hashText(raw)).Take(&row).Error
		if err != nil {
			return identity.User{}, apiKeyAuth{}, identity.ErrInvalid
		}
		var scopes []string
		_ = json.Unmarshal(row.Scopes, &scopes)
		allowed := scope == ""
		for _, sc := range scopes {
			if sc == scope || sc == "*" {
				allowed = true
			}
		}
		if !allowed {
			return identity.User{}, apiKeyAuth{}, identity.ErrInvalid
		}
		if row.QuotaPoints != nil && parseDecimal(row.UsedPoints) >= parseDecimal(*row.QuotaPoints) {
			return identity.User{}, apiKeyAuth{}, billing.ErrInsufficientBalance
		}
		if err := s.checkAPIKeyRateLimit(r, row.ID, row.RateLimitPerMinute); err != nil {
			return identity.User{}, apiKeyAuth{}, err
		}
		_ = s.db.WithContext(r.Context()).Exec(`UPDATE api_key SET last_used_at=UTC_TIMESTAMP(6) WHERE id=?`, row.ID).Error
		return identity.User{ID: row.UserID, TenantID: row.TenantID, Account: row.Account}, apiKeyAuth{ID: row.ID, QuotaPoints: row.QuotaPoints, UsedPoints: row.UsedPoints}, nil
	}
	user, _, err := s.current(r)
	return user, apiKeyAuth{}, err
}

func (s *server) currentOrAPIKey(r *http.Request) (identity.User, string, error) {
	user, _, err := s.currentOrAPIKeyScope(r, "")
	return user, "", err
}

// checkAPIKeyRateLimit is a fixed-window per-key limit in Redis (the same
// atomic script as auth attempts). A missing Redis client (unit tests)
// skips the check; a Redis error fails closed.
func (s *server) checkAPIKeyRateLimit(r *http.Request, keyID int64, limit int) error {
	if s.redis == nil || limit <= 0 {
		return nil
	}
	n, err := attempts.Run(r.Context(), s.redis, []string{fmt.Sprintf("agi:apikey:%d", keyID)}, "increment").Int()
	if err != nil {
		s.log.Error("api_key_rate_limit_unavailable", "error", err)
		return billing.ErrRateLimited
	}
	if n > limit {
		return billing.ErrRateLimited
	}
	return nil
}

func (s *server) distributionInfo(w http.ResponseWriter, r *http.Request) {
	user, _, err := s.current(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// Ensure invite code + account exist.
	code := fmt.Sprintf("u%d-%s", user.ID, randNo("inv")[4:12])
	_ = s.db.WithContext(r.Context()).Exec(`INSERT INTO distribution_relation (tenant_id,user_id,invite_code) VALUES (?,?,?) ON DUPLICATE KEY UPDATE invite_code=invite_code`, user.TenantID, user.ID, code).Error
	_ = s.db.WithContext(r.Context()).Exec(`INSERT INTO distribution_account (tenant_id,user_id) VALUES (?,?) ON DUPLICATE KEY UPDATE user_id=user_id`, user.TenantID, user.ID).Error
	s.rows(w, r, `SELECT r.invite_code,a.pending,a.available,a.frozen,a.withdrawn FROM distribution_relation r JOIN distribution_account a ON a.tenant_id=r.tenant_id AND a.user_id=r.user_id WHERE r.tenant_id=? AND r.user_id=?`, user.TenantID, user.ID)
}
func (s *server) createWithdrawal(w http.ResponseWriter, r *http.Request) {
	user, _, err := s.current(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in struct {
		AmountMinor    int64  `json:"amount_minor"`
		Method         string `json:"method"`
		AccountRef     string `json:"account_ref"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	in.Method = strings.TrimSpace(in.Method)
	in.AccountRef = strings.TrimSpace(in.AccountRef)
	idempotencyKey := strings.TrimSpace(in.IdempotencyKey)
	if idempotencyKey == "" {
		idempotencyKey = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	}
	if in.AmountMinor <= 0 || in.Method == "" || in.AccountRef == "" || len(idempotencyKey) > 128 {
		s.fail(w, r, billing.ErrInput)
		return
	}
	// A supplied idempotency key deterministically names the withdrawal,
	// so a retry returns the original row instead of freezing twice.
	withdrawNo := randNo("withdraw")
	if idempotencyKey != "" {
		withdrawNo = "withdraw_" + fmt.Sprintf("%x", hashText(fmt.Sprintf("%d:%d:%s", user.TenantID, user.ID, idempotencyKey)))[:24]
	}
	state := "pending"
	err = s.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		var cfg struct {
			Enabled          bool
			MinWithdrawMinor int64
		}
		if err := tx.Table("distribution_config").Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id=?", user.TenantID).Take(&cfg).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return billing.ErrInput
			}
			return err
		}
		if !cfg.Enabled || in.AmountMinor < cfg.MinWithdrawMinor {
			return billing.ErrInput
		}
		if idempotencyKey != "" {
			var existing struct {
				AmountMinor         int64
				DestinationSnapshot []byte
				State               string
			}
			lookup := tx.Table("distribution_withdrawal").
				Select("amount_minor,destination_snapshot,state").
				Where("tenant_id=? AND user_id=? AND withdraw_no=?", user.TenantID, user.ID, withdrawNo).
				Take(&existing)
			if lookup.Error == nil {
				var snap struct {
					Method     string `json:"method"`
					AccountRef string `json:"account_ref"`
				}
				_ = json.Unmarshal(existing.DestinationSnapshot, &snap)
				if existing.AmountMinor != in.AmountMinor || snap.Method != in.Method || snap.AccountRef != in.AccountRef {
					return billing.ErrConflict
				}
				state = existing.State
				return nil
			}
			if !errors.Is(lookup.Error, gorm.ErrRecordNotFound) {
				return lookup.Error
			}
		}
		// Settle matured commissions first.
		if err := tx.Exec(`UPDATE distribution_account a JOIN (SELECT beneficiary_user_id,SUM(amount_minor-reversed_minor) amt FROM distribution_commission WHERE tenant_id=? AND beneficiary_user_id=? AND status='pending' AND settle_at<=UTC_TIMESTAMP(6) GROUP BY beneficiary_user_id) c ON c.beneficiary_user_id=a.user_id SET a.pending=GREATEST(a.pending-c.amt,0),a.available=a.available+c.amt WHERE a.tenant_id=? AND a.user_id=?`, user.TenantID, user.ID, user.TenantID, user.ID).Error; err != nil {
			return err
		}
		_ = tx.Exec(`UPDATE distribution_commission SET status='available' WHERE tenant_id=? AND beneficiary_user_id=? AND status='pending' AND settle_at<=UTC_TIMESTAMP(6)`, user.TenantID, user.ID).Error
		_ = tx.Exec(`INSERT INTO distribution_account (tenant_id,user_id) VALUES (?,?) ON DUPLICATE KEY UPDATE user_id=user_id`, user.TenantID, user.ID).Error
		var acct struct{ Available int64 }
		if err := tx.Table("distribution_account").Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id=? AND user_id=?", user.TenantID, user.ID).Take(&acct).Error; err != nil {
			return err
		}
		if acct.Available < in.AmountMinor {
			return billing.ErrInsufficientBalance
		}
		if err := tx.Exec(`INSERT INTO distribution_withdraw_account (tenant_id,user_id,method,account_ref) VALUES (?,?,?,?)`, user.TenantID, user.ID, in.Method, in.AccountRef).Error; err != nil {
			return err
		}
		var accountID int64
		tx.Raw(`SELECT LAST_INSERT_ID()`).Scan(&accountID)
		snap, _ := json.Marshal(in)
		if err := tx.Exec(`INSERT INTO distribution_withdrawal (tenant_id,user_id,withdraw_no,account_id,amount_minor,destination_snapshot,state) VALUES (?,?,?,?,?,?,'pending')`, user.TenantID, user.ID, withdrawNo, accountID, in.AmountMinor, snap).Error; err != nil {
			return err
		}
		return tx.Exec(`UPDATE distribution_account SET available=available-?,frozen=frozen+? WHERE tenant_id=? AND user_id=?`, in.AmountMinor, in.AmountMinor, user.TenantID, user.ID).Error
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, 201, map[string]any{"withdraw_no": withdrawNo, "state": state})
}

func (s *server) storageInfo(w http.ResponseWriter, r *http.Request) {
	user, _, err := s.current(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_ = s.db.WithContext(r.Context()).Exec(`INSERT INTO tenant_storage_config (tenant_id) VALUES (?) ON DUPLICATE KEY UPDATE tenant_id=tenant_id`, user.TenantID).Error
	s.rows(w, r, `SELECT quota_bytes,used_bytes,retention_days FROM tenant_storage_config WHERE tenant_id=?`, user.TenantID)
}
func (s *server) listConversations(w http.ResponseWriter, r *http.Request) {
	user, _, err := s.current(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.rows(w, r, `SELECT id,title,model,created_at,updated_at FROM chat_conversation WHERE tenant_id=? AND user_id=? ORDER BY updated_at DESC LIMIT 100`, user.TenantID, user.ID)
}
