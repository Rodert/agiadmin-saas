package httpapi

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"agiadmin/backend/internal/billing"
	"agiadmin/backend/internal/modelhub"
	"agiadmin/backend/internal/system"
	"agiadmin/backend/internal/task"
	"agiadmin/backend/payment"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *server) extendedAdmin(mux routeRegistrar, platform bool, protect adminGuard) {
	if platform {
		mux.HandleFunc("POST /v1/admin/tenants/{tenant}/supply-purchases", protect("commerce", s.supplyPurchase))
		mux.HandleFunc("POST /v1/admin/tenants/{tenant}/annual-fees", protect("commerce", s.annualFee))
		s.domainRoutes(mux, protect)
		mux.HandleFunc("GET /v1/admin/content/{type}/{id}", protect("commerce", s.reviewContent))
		mux.HandleFunc("POST /v1/admin/jobs/{id}/replay", protect("commerce", s.replayJob))
		mux.HandleFunc("GET /v1/admin/finance", protect("commerce", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
			s.rows(w, r, `SELECT * FROM finance_adjustment ORDER BY id DESC LIMIT 100`)
		}))
	}
	mux.HandleFunc("GET /v1/admin/call-logs", protect("call-logs", func(w http.ResponseWriter, r *http.Request, scopeID int64, _ adminActor) {
		s.callLogs(w, r, scopeID, platform)
	}))
	mux.HandleFunc("GET /v1/admin/call-logs/options", protect("call-logs", func(w http.ResponseWriter, r *http.Request, scopeID int64, _ adminActor) {
		s.callLogOptions(w, r, scopeID, platform)
	}))
	mux.HandleFunc("GET /v1/admin/supply-purchases", protect("commerce", func(w http.ResponseWriter, r *http.Request, scopeID int64, _ adminActor) {
		s.supplyRecords(w, r, scopeID, platform)
	}))
	mux.HandleFunc("GET /v1/admin/annual-fees", protect("commerce", func(w http.ResponseWriter, r *http.Request, scopeID int64, _ adminActor) {
		s.annualFeeRecords(w, r, scopeID, platform)
	}))
	mux.HandleFunc("GET /v1/admin/commerce", protect("commerce", func(w http.ResponseWriter, r *http.Request, scopeID int64, _ adminActor) {
		tenantID := scopeID
		if platform {
			tenantID, _ = strconv.ParseInt(r.URL.Query().Get("tenant_id"), 10, 64)
		}
		var out map[string]any
		s.db.WithContext(r.Context()).Raw(`SELECT (SELECT COUNT(*) FROM recharge_order WHERE tenant_id=?) AS recharge_orders,(SELECT COUNT(*) FROM distribution_withdrawal WHERE tenant_id=? AND state='pending') AS pending_withdrawals,(SELECT COALESCE(available_points,0) FROM tenant WHERE id=?) AS supply_points`, tenantID, tenantID, tenantID).Scan(&out)
		reply(w, 200, out)
	}))
	mux.HandleFunc("POST /v1/admin/recharge-packages", protect("commerce", s.savePackage))
	mux.HandleFunc("POST /v1/admin/membership-plans", protect("commerce", s.savePlan))
	mux.HandleFunc("POST /v1/admin/payment-merchants", protect("commerce", s.saveMerchant))
	mux.HandleFunc("POST /v1/admin/redemption-batches", protect("redemption-codes", s.createCodes))
	mux.HandleFunc("GET /v1/admin/redemption-codes", protect("redemption-codes", func(w http.ResponseWriter, r *http.Request, scopeID int64, _ adminActor) {
		s.redemptionCodes(w, r, scopeID, platform)
	}))
	mux.HandleFunc("POST /v1/admin/redemption-codes/{id}/void", protect("redemption-codes", func(w http.ResponseWriter, r *http.Request, scopeID int64, _ adminActor) {
		s.voidRedemptionCode(w, r, scopeID, platform)
	}))
	mux.HandleFunc("GET /v1/admin/withdrawals", protect("commerce", func(w http.ResponseWriter, r *http.Request, scopeID int64, _ adminActor) {
		tenantID := scopeID
		if platform {
			tenantID, _ = strconv.ParseInt(r.URL.Query().Get("tenant_id"), 10, 64)
		}
		if tenantID > 0 {
			s.rows(w, r, `SELECT id,withdraw_no,tenant_id,user_id,amount_minor,state,payout_ref,created_at FROM distribution_withdrawal WHERE tenant_id=? ORDER BY id DESC LIMIT 100`, tenantID)
			return
		}
		s.rows(w, r, `SELECT id,withdraw_no,tenant_id,user_id,amount_minor,state,payout_ref,created_at FROM distribution_withdrawal ORDER BY id DESC LIMIT 100`)
	}))
	mux.HandleFunc("POST /v1/admin/withdrawals/{id}/review", protect("commerce", s.reviewWithdrawal))
	mux.HandleFunc("PUT /v1/admin/storage", protect("commerce", s.saveStorage))
	mux.HandleFunc("PUT /v1/admin/distribution-config", protect("commerce", s.saveDistribution))
	mux.HandleFunc("POST /v1/admin/finance-adjustments", protect("commerce", s.financeAdjustment))
	mux.HandleFunc("GET /v1/admin/tasks-meta", protect("commerce", func(w http.ResponseWriter, r *http.Request, scopeID int64, _ adminActor) {
		// Tenant admins see metadata only, never prompt/chat content.
		s.rows(w, r, `SELECT id,task_no,user_id,app_code,operation,status,estimated_points,actual_points,created_at,finished_at FROM ai_task WHERE tenant_id=? ORDER BY id DESC LIMIT 100`, scopeID)
	}))
	mux.HandleFunc("GET /v1/admin/troubleshoot/{taskNo}", protect("commerce", func(w http.ResponseWriter, r *http.Request, scopeID int64, _ adminActor) {
		// Reserved troubleshooting interface: metadata + events, no real content.
		s.rows(w, r, `SELECT t.task_no,t.status,e.event_type,e.detail,e.created_at FROM ai_task t LEFT JOIN task_event e ON e.tenant_id=t.tenant_id AND e.task_id=t.id WHERE t.tenant_id=? AND t.task_no=? ORDER BY e.id`, scopeID, r.PathValue("taskNo"))
	}))
}

// supplyRecords / annualFeeRecords: read-only 上分/年费 records. Platform may
// filter by tenant_id; tenant scope is forced to its own tenant.
func (s *server) recordPage(w http.ResponseWriter, r *http.Request, scopeID int64, platform bool, countSQL, listSQL string) {
	tenantID := scopeID
	if platform {
		tenantID, _ = strconv.ParseInt(r.URL.Query().Get("tenant_id"), 10, 64)
	}
	page, pageSize, ok := moderationPage(r)
	if !ok || pageSize > 200 {
		s.fail(w, r, billing.ErrInput)
		return
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	var total int64
	db := s.db.WithContext(r.Context())
	if err := db.Raw(countSQL, tenantID, tenantID).Scan(&total).Error; err != nil {
		s.fail(w, r, err)
		return
	}
	var items []map[string]any
	if err := db.Raw(listSQL, tenantID, tenantID, pageSize, (page-1)*pageSize).Scan(&items).Error; err != nil {
		s.fail(w, r, err)
		return
	}
	if items == nil {
		items = []map[string]any{}
	}
	reply(w, 200, map[string]any{"items": items, "total": total, "page": page, "page_size": pageSize})
}
func (s *server) supplyRecords(w http.ResponseWriter, r *http.Request, scopeID int64, platform bool) {
	s.recordPage(w, r, scopeID, platform,
		`SELECT COUNT(*) FROM supply_purchase WHERE (?=0 OR tenant_id=?)`,
		`SELECT p.id,p.purchase_no,p.tenant_id,t.name AS tenant_name,t.sn AS tenant_sn,p.amount_minor,p.currency,p.points,p.proof_ref,p.status,p.operator_id,COALESCE(a.account,'') AS operator_account,p.created_at FROM supply_purchase p JOIN tenant t ON t.id=p.tenant_id LEFT JOIN platform_admin a ON a.id=p.operator_id WHERE (?=0 OR p.tenant_id=?) ORDER BY p.id DESC LIMIT ? OFFSET ?`)
}
func (s *server) annualFeeRecords(w http.ResponseWriter, r *http.Request, scopeID int64, platform bool) {
	s.recordPage(w, r, scopeID, platform,
		`SELECT COUNT(*) FROM tenant_annual_fee WHERE (?=0 OR tenant_id=?)`,
		`SELECT f.id,f.tenant_id,t.name AS tenant_name,t.sn AS tenant_sn,f.amount_minor,f.currency,f.starts_at,f.expires_at,f.status,f.proof_ref,f.operator_id,COALESCE(a.account,'') AS operator_account,f.created_at FROM tenant_annual_fee f JOIN tenant t ON t.id=f.tenant_id LEFT JOIN platform_admin a ON a.id=f.operator_id WHERE (?=0 OR f.tenant_id=?) ORDER BY f.id DESC LIMIT ? OFFSET ?`)
}

func tenantParam(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.PathValue("tenant"), 10, 64)
	return id
}

func (s *server) supplyPurchase(w http.ResponseWriter, r *http.Request, _ int64, actor adminActor) {
	tenantID := tenantParam(r)
	var in struct {
		AmountMinor int64  `json:"amount_minor"`
		Currency    string `json:"currency"`
		Points      string `json:"points"`
		ProofRef    string `json:"proof_ref"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	if in.Currency == "" {
		in.Currency = "CNY"
	}
	if tenantID <= 0 || in.AmountMinor <= 0 || in.Points == "" || in.ProofRef == "" {
		s.fail(w, r, billing.ErrInput)
		return
	}
	purchaseNo := randNo("supply")
	err := s.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`INSERT INTO supply_purchase (tenant_id,purchase_no,amount_minor,currency,points,proof_ref,operator_id) VALUES (?,?,?,?,?,?,?)`, tenantID, purchaseNo, in.AmountMinor, in.Currency, in.Points, in.ProofRef, actor.ID).Error; err != nil {
			return err
		}
		var t struct{ Available, Frozen string }
		if err := tx.Table("tenant").Clauses(clause.Locking{Strength: "UPDATE"}).Select("available_points AS available,frozen_points AS frozen").Where("id=?", tenantID).Take(&t).Error; err != nil {
			return err
		}
		after := addDecimal(t.Available, in.Points)
		if err := tx.Exec(`INSERT INTO point_log (tenant_id,account_type,account_id,source_type,source_no,entry_type,available_before,available_delta,available_after,frozen_before,frozen_delta,frozen_after,actor_type,actor_id,reason) VALUES (?,'tenant',?,'supply_purchase',?,'credit',?,?,?,?,0,?,'platform_admin',?,'对公采购供货积分')`,
			tenantID, tenantID, purchaseNo, t.Available, in.Points, after, t.Frozen, t.Frozen, actor.ID).Error; err != nil {
			return err
		}
		return tx.Exec(`UPDATE tenant SET available_points=? WHERE id=?`, after, tenantID).Error
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, 201, map[string]any{"purchase_no": purchaseNo, "points": in.Points})
}
func (s *server) annualFee(w http.ResponseWriter, r *http.Request, _ int64, actor adminActor) {
	tenantID := tenantParam(r)
	var in struct {
		AmountMinor int64  `json:"amount_minor"`
		Currency    string `json:"currency"`
		Years       int    `json:"years"`
		ProofRef    string `json:"proof_ref"`
		Suspend     bool   `json:"suspend"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	if in.Currency == "" {
		in.Currency = "CNY"
	}
	in.ProofRef = strings.TrimSpace(in.ProofRef)
	if tenantID <= 0 || in.AmountMinor <= 0 || in.ProofRef == "" || len(in.ProofRef) > 255 ||
		in.Years < 1 || in.Years > 10 || len(in.Currency) > 12 {
		s.fail(w, r, billing.ErrInput)
		return
	}
	now := time.Now().UTC()
	var expires time.Time
	err := s.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		var tenantRow struct {
			ContractExpiresAt *time.Time
		}
		if err := tx.Table("tenant").Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("contract_expires_at").Where("id=?", tenantID).Take(&tenantRow).Error; err != nil {
			return err
		}
		// Proof idempotency: the same proof for this tenant returns the
		// original record instead of extending twice; a different amount
		// under the same proof is a conflict.
		var prior struct {
			AmountMinor int64
			Currency    string
			ExpiresAt   time.Time
		}
		lookup := tx.Table("tenant_annual_fee").
			Select("amount_minor,currency,expires_at").
			Where("tenant_id=? AND proof_ref=?", tenantID, in.ProofRef).Take(&prior)
		if lookup.Error == nil {
			if prior.AmountMinor != in.AmountMinor || prior.Currency != in.Currency {
				return billing.ErrConflict
			}
			expires = prior.ExpiresAt
			return nil
		}
		if !errors.Is(lookup.Error, gorm.ErrRecordNotFound) {
			return lookup.Error
		}
		// Renewal stacks on the current contract expiry when still valid.
		base := now
		if tenantRow.ContractExpiresAt != nil && tenantRow.ContractExpiresAt.After(base) {
			base = *tenantRow.ContractExpiresAt
		}
		expires = base.AddDate(in.Years, 0, 0)
		if err := tx.Exec(`INSERT INTO tenant_annual_fee (tenant_id,amount_minor,currency,starts_at,expires_at,proof_ref,operator_id) VALUES (?,?,?,?,?,?,?)`, tenantID, in.AmountMinor, in.Currency, base, expires, in.ProofRef, actor.ID).Error; err != nil {
			return err
		}
		status := "active"
		if in.Suspend {
			status = "suspended"
		}
		return tx.Exec(`UPDATE tenant SET contract_expires_at=?,status=? WHERE id=?`, expires, status, tenantID).Error
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, 201, map[string]any{"expires_at": expires})
}

func (s *server) reviewContent(w http.ResponseWriter, r *http.Request, _ int64, actor adminActor) {
	typ := r.PathValue("type")
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	reason := strings.TrimSpace(r.URL.Query().Get("reason"))
	if reason == "" || len(reason) > 255 {
		s.fail(w, r, billing.ErrInput)
		return
	}
	var tenantID int64
	var content string
	var err error
	switch typ {
	case "chat":
		err = s.db.WithContext(r.Context()).Raw(`SELECT tenant_id,content FROM chat_message WHERE id=?`, id).Row().Scan(&tenantID, &content)
	case "image":
		err = s.db.WithContext(r.Context()).Raw(`SELECT tenant_id,prompt FROM image_task WHERE id=?`, id).Row().Scan(&tenantID, &content)
	default:
		s.fail(w, r, billing.ErrInput)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.db.WithContext(r.Context()).Exec(`INSERT INTO content_access_log (tenant_id,admin_id,resource_type,resource_id,reason) VALUES (?,?,?,?,?)`, tenantID, actor.ID, typ, id, reason).Error; err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, 200, map[string]any{"tenant_id": tenantID, "type": typ, "id": id, "content": content})
}
func (s *server) replayJob(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := task.ReplayDead(r.Context(), s.db, id); err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, 200, map[string]string{"status": "pending"})
}
func (s *server) savePackage(w http.ResponseWriter, r *http.Request, scopeID int64, _ adminActor) {
	var in struct {
		Code        string `json:"package_code"`
		PriceMinor  int64  `json:"price_minor"`
		GrantPoints string `json:"grant_points"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	if scopeID == 0 || in.Code == "" || in.PriceMinor <= 0 || in.GrantPoints == "" {
		s.fail(w, r, billing.ErrInput)
		return
	}
	err := s.db.WithContext(r.Context()).Exec(`INSERT INTO recharge_package (tenant_id,package_code,price_minor,grant_points,status) VALUES (?,?,?,?,'active') ON DUPLICATE KEY UPDATE price_minor=VALUES(price_minor),grant_points=VALUES(grant_points),status='active'`, scopeID, in.Code, in.PriceMinor, in.GrantPoints).Error
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(204)
}
func (s *server) savePlan(w http.ResponseWriter, r *http.Request, scopeID int64, _ adminActor) {
	var in struct {
		Code         string   `json:"plan_code"`
		Name         string   `json:"name"`
		PriceMinor   int64    `json:"sale_price_minor"`
		DurationDays *int     `json:"duration_days"`
		Apps         []string `json:"apps"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	if scopeID == 0 || in.Code == "" || in.Name == "" || in.PriceMinor < 0 ||
		(in.DurationDays != nil && (*in.DurationDays <= 0 || *in.DurationDays > 36500)) {
		s.fail(w, r, billing.ErrInput)
		return
	}
	for _, appCode := range in.Apps {
		if appCode != "chat" && appCode != "image" {
			s.fail(w, r, billing.ErrInput)
			return
		}
	}
	err := s.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`INSERT INTO membership_plan (tenant_id,plan_code,name,sale_price_minor,duration_days,status) VALUES (?,?,?,?,?,'active') ON DUPLICATE KEY UPDATE name=VALUES(name),sale_price_minor=VALUES(sale_price_minor),duration_days=VALUES(duration_days),status='active'`, scopeID, in.Code, in.Name, in.PriceMinor, in.DurationDays).Error; err != nil {
			return err
		}
		var planID int64
		tx.Raw(`SELECT id FROM membership_plan WHERE tenant_id=? AND plan_code=?`, scopeID, in.Code).Scan(&planID)
		for _, appCode := range in.Apps {
			if err := tx.Exec(`INSERT INTO membership_plan_app (tenant_id,plan_id,app_code,entitlement) VALUES (?,?,?,JSON_OBJECT()) ON DUPLICATE KEY UPDATE entitlement=VALUES(entitlement)`, scopeID, planID, appCode).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(204)
}
func (s *server) saveMerchant(w http.ResponseWriter, r *http.Request, scopeID int64, _ adminActor) {
	var in struct {
		Channel       string `json:"channel"`
		MerchantNo    string `json:"merchant_no"`
		Name          string `json:"name"`
		GatewayURL    string `json:"gateway_url"`
		AppID         string `json:"app_id"`
		CredentialRef string `json:"credential_ref"`
		PaymentKey    string `json:"payment_key"`
		DisplayName   string `json:"display_name"`
		Currency      string `json:"currency"`
		AmountScale   int    `json:"amount_scale"`
		UpstreamType  string `json:"upstream_type"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	in.Channel = strings.ToLower(strings.TrimSpace(in.Channel))
	in.CredentialRef = strings.TrimSpace(in.CredentialRef)
	in.GatewayURL = strings.TrimSpace(in.GatewayURL)
	if scopeID == 0 || in.MerchantNo == "" || in.PaymentKey == "" ||
		(in.Channel != "alipay" && in.Channel != "epay" && in.Channel != "wechat") ||
		!validCredentialRef(in.CredentialRef) ||
		payment.ValidateGatewayURL(in.GatewayURL) != nil ||
		in.AmountScale < 0 || in.AmountScale > 8 {
		s.fail(w, r, billing.ErrInput)
		return
	}
	if in.Currency == "" {
		in.Currency = "CNY"
	}
	if in.AmountScale == 0 {
		in.AmountScale = 2
	}
	if in.DisplayName == "" {
		in.DisplayName = in.Channel
	}
	err := s.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		// payment_key is globally unique: any existing key conflicts.
		// Never upsert, which could silently reassign the key (and its
		// checkout traffic) to another merchant/owner.
		var existing struct{ MerchantID int64 }
		lookup := tx.Raw(`SELECT merchant_id FROM payment_merchant_method WHERE payment_key=? FOR UPDATE`, in.PaymentKey).Scan(&existing)
		if lookup.Error != nil {
			return lookup.Error
		}
		if lookup.RowsAffected > 0 {
			return billing.ErrConflict
		}
		if err := tx.Exec(`INSERT INTO payment_merchant (owner_type,owner_id,channel,merchant_no,name,gateway_url,app_id,credential_ref,status) VALUES ('tenant',?,?,?,?,?,?,?,'active')`, scopeID, in.Channel, in.MerchantNo, in.Name, in.GatewayURL, in.AppID, in.CredentialRef).Error; err != nil {
			return err
		}
		var merchantID int64
		tx.Raw(`SELECT LAST_INSERT_ID()`).Scan(&merchantID)
		return tx.Exec(`INSERT INTO payment_merchant_method (merchant_id,payment_key,display_name,currency,amount_scale,upstream_type,status) VALUES (?,?,?,?,?,?,'active')`, merchantID, in.PaymentKey, in.DisplayName, in.Currency, in.AmountScale, in.UpstreamType).Error
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(204)
}

// Redemption codes are looked up by hash; the full code is stored AES-GCM
// encrypted so unused codes can be copied from the list later.
func (s *server) encryptCode(code string) ([]byte, error) {
	key := sha256.Sum256(s.cfg.TokenKey)
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, []byte(code), nil), nil
}

func (s *server) decryptCode(data []byte) (string, error) {
	key := sha256.Sum256(s.cfg.TokenKey)
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil || len(data) < gcm.NonceSize() {
		return "", errors.New("invalid code cipher")
	}
	plain, err := gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], nil)
	return string(plain), err
}

func (s *server) createCodes(w http.ResponseWriter, r *http.Request, scopeID int64, actor adminActor) {
	var in struct {
		TenantID int64  `json:"tenant_id"`
		Name     string `json:"name"`
		Points   string `json:"points"`
		Count    int    `json:"count"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	// Redemption codes are issued by tenants only. The platform console
	// keeps query/void oversight but cannot generate codes.
	if scopeID == 0 {
		s.fail(w, r, system.ErrForbidden)
		return
	}
	tenantID := scopeID
	issuer := "tenant"
	if tenantID <= 0 || in.Points == "" || in.Count <= 0 || in.Count > 1000 {
		s.fail(w, r, billing.ErrInput)
		return
	}
	codes := []string{}
	err := s.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`INSERT INTO redemption_batch (tenant_id,issuer_type,issuer_id,name,points,total_count) VALUES (?,?,?,?,?,?)`, tenantID, issuer, actor.ID, in.Name, in.Points, in.Count).Error; err != nil {
			return err
		}
		var batchID int64
		tx.Raw(`SELECT LAST_INSERT_ID()`).Scan(&batchID)
		for i := 0; i < in.Count; i++ {
			code := strings.ToUpper(randNo("code")[5:21])
			codes = append(codes, code)
			cipherText, err := s.encryptCode(code)
			if err != nil {
				return err
			}
			if err := tx.Exec(`INSERT INTO redemption_code (tenant_id,batch_id,code_hash,code_hint,code_cipher) VALUES (?,?,?,?,?)`, tenantID, batchID, hashText(code), code[:4]+"...", cipherText).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, 201, map[string]any{"codes": codes, "issuer_type": issuer, "tenant_id": tenantID})
}
func (s *server) reviewWithdrawal(w http.ResponseWriter, r *http.Request, scopeID int64, actor adminActor) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in struct {
		Approve   bool   `json:"approve"`
		PayoutRef string `json:"payout_ref"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	in.PayoutRef = strings.TrimSpace(in.PayoutRef)
	if in.Approve && (in.PayoutRef == "" || len(in.PayoutRef) > 160) {
		s.fail(w, r, billing.ErrInput)
		return
	}
	err := s.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		var row struct {
			UserID, AmountMinor int64
			State               string
		}
		if err := tx.Table("distribution_withdrawal").Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id=? AND id=?", scopeID, id).Take(&row).Error; err != nil {
			return err
		}
		if row.State != "pending" {
			return billing.ErrConflict
		}
		if in.Approve {
			if err := tx.Exec(`UPDATE distribution_withdrawal SET state='paid',reviewer_id=?,payout_ref=?,paid_at=UTC_TIMESTAMP(6) WHERE id=?`, actor.ID, in.PayoutRef, id).Error; err != nil {
				return err
			}
			return tx.Exec(`UPDATE distribution_account SET frozen=frozen-?,withdrawn=withdrawn+? WHERE tenant_id=? AND user_id=?`, row.AmountMinor, row.AmountMinor, scopeID, row.UserID).Error
		}
		if err := tx.Exec(`UPDATE distribution_withdrawal SET state='rejected',reviewer_id=? WHERE id=?`, actor.ID, id).Error; err != nil {
			return err
		}
		return tx.Exec(`UPDATE distribution_account SET frozen=frozen-?,available=available+? WHERE tenant_id=? AND user_id=?`, row.AmountMinor, row.AmountMinor, scopeID, row.UserID).Error
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(204)
}
func (s *server) saveStorage(w http.ResponseWriter, r *http.Request, scopeID int64, _ adminActor) {
	var in struct {
		QuotaBytes    int64 `json:"quota_bytes"`
		RetentionDays int   `json:"retention_days"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	if scopeID == 0 || in.QuotaBytes < 0 || !(in.RetentionDays == 7 || in.RetentionDays == 30 || in.RetentionDays == 90 || in.RetentionDays == 365) {
		s.fail(w, r, billing.ErrInput)
		return
	}
	err := s.db.WithContext(r.Context()).Exec(`INSERT INTO tenant_storage_config (tenant_id,quota_bytes,retention_days) VALUES (?,?,?) ON DUPLICATE KEY UPDATE quota_bytes=VALUES(quota_bytes),retention_days=VALUES(retention_days)`, scopeID, in.QuotaBytes, in.RetentionDays).Error
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(204)
}
func (s *server) saveDistribution(w http.ResponseWriter, r *http.Request, scopeID int64, _ adminActor) {
	var in struct {
		Enabled          bool  `json:"enabled"`
		Level1Bps        int   `json:"level1_bps"`
		Level2Bps        int   `json:"level2_bps"`
		SettleDays       int   `json:"settle_days"`
		MinWithdrawMinor int64 `json:"min_withdraw_minor"`
		ChannelFeeBps    int   `json:"channel_fee_bps"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	if scopeID == 0 || in.Level1Bps < 0 || in.Level2Bps < 0 || in.Level1Bps+in.Level2Bps > 10000 || in.SettleDays < 0 || in.MinWithdrawMinor < 0 || in.ChannelFeeBps < 0 || in.ChannelFeeBps > 10000 {
		s.fail(w, r, billing.ErrInput)
		return
	}
	err := s.db.WithContext(r.Context()).Exec(`INSERT INTO distribution_config (tenant_id,enabled,max_level,level1_bps,level2_bps,settle_days,min_withdraw_minor,channel_fee_bps) VALUES (?,?,2,?,?,?,?,?) ON DUPLICATE KEY UPDATE enabled=VALUES(enabled),level1_bps=VALUES(level1_bps),level2_bps=VALUES(level2_bps),settle_days=VALUES(settle_days),min_withdraw_minor=VALUES(min_withdraw_minor),channel_fee_bps=VALUES(channel_fee_bps)`, scopeID, in.Enabled, in.Level1Bps, in.Level2Bps, in.SettleDays, in.MinWithdrawMinor, in.ChannelFeeBps).Error
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(204)
}
func (s *server) financeAdjustment(w http.ResponseWriter, r *http.Request, scopeID int64, actor adminActor) {
	var in struct {
		TenantID    int64  `json:"tenant_id"`
		Kind        string `json:"kind"`
		AmountMinor int64  `json:"amount_minor"`
		Points      string `json:"points"`
		UserID      *int64 `json:"user_id"`
		Reason      string `json:"reason"`
		ProofRef    string `json:"proof_ref"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	tenantID := scopeID
	operatorType := "tenant_admin"
	if scopeID == 0 {
		tenantID = in.TenantID
		operatorType = "platform_admin"
	}
	if tenantID <= 0 || in.Kind == "" || in.Reason == "" {
		s.fail(w, r, billing.ErrInput)
		return
	}
	no := randNo("adjust")
	err := s.db.WithContext(r.Context()).Exec(`INSERT INTO finance_adjustment (tenant_id,adjustment_no,kind,amount_minor,points,user_id,reason,proof_ref,operator_type,operator_id) VALUES (?,?,?,?,?,?,?,?,?,?)`, tenantID, no, in.Kind, in.AmountMinor, in.Points, in.UserID, in.Reason, in.ProofRef, operatorType, actor.ID).Error
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, 201, map[string]string{"adjustment_no": no, "note": fmt.Sprint("recorded")})
}

// callLogs pages call details. Tenant admins only ever see their own tenant;
// platform admins may filter by tenant.
func (s *server) callLogs(w http.ResponseWriter, r *http.Request, scopeID int64, platform bool) {
	query := r.URL.Query()
	filter := billing.CallLogFilter{
		Model:   strings.TrimSpace(query.Get("model")),
		Status:  strings.TrimSpace(query.Get("status")),
		AppCode: strings.TrimSpace(query.Get("app_code")),
	}
	parseID := func(name string) (int64, bool) {
		raw := query.Get(name)
		if raw == "" {
			return 0, true
		}
		id, err := strconv.ParseInt(raw, 10, 64)
		return id, err == nil && id > 0
	}
	var ok bool
	if filter.UserID, ok = parseID("user_id"); !ok {
		s.fail(w, r, billing.ErrInput)
		return
	}
	if filter.APIKeyID, ok = parseID("api_key_id"); !ok {
		s.fail(w, r, billing.ErrInput)
		return
	}
	if filter.APIKeyID == 0 {
		if filter.APIKeyID, ok = parseID("key_id"); !ok {
			s.fail(w, r, billing.ErrInput)
			return
		}
	}
	if filter.ChannelID, ok = parseID("channel_id"); !ok {
		s.fail(w, r, billing.ErrInput)
		return
	}
	if platform {
		if filter.TenantID, ok = parseID("tenant_id"); !ok {
			s.fail(w, r, billing.ErrInput)
			return
		}
	} else {
		filter.TenantID = scopeID
	}
	parseTime := func(name string) (*time.Time, bool) {
		raw := query.Get(name)
		if raw == "" {
			return nil, true
		}
		for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
			if parsed, err := time.ParseInLocation(layout, raw, time.UTC); err == nil {
				return &parsed, true
			}
		}
		return nil, false
	}
	if filter.From, ok = parseTime("from"); !ok {
		s.fail(w, r, billing.ErrInput)
		return
	}
	if filter.To, ok = parseTime("to"); !ok {
		s.fail(w, r, billing.ErrInput)
		return
	}
	if raw := query.Get("page"); raw != "" {
		page, err := strconv.Atoi(raw)
		if err != nil || page < 1 {
			s.fail(w, r, billing.ErrInput)
			return
		}
		filter.Page = page
	}
	if raw := query.Get("page_size"); raw != "" {
		size, err := strconv.Atoi(raw)
		if err != nil || size < 1 || size > 200 {
			s.fail(w, r, billing.ErrInput)
			return
		}
		filter.PageSize = size
	}
	page, err := billing.CallLogs(r.Context(), s.db, filter)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if channels, err := modelhub.ListChannels(r.Context(), s.db); err == nil {
		byID := make(map[int64]modelhub.Channel, len(channels))
		for _, channel := range channels {
			byID[channel.ID] = channel
		}
		for i := range page.Items {
			if channel, exists := byID[page.Items[i].ChannelID]; exists {
				page.Items[i].ChannelCode = channel.Code
				page.Items[i].ChannelName = channel.Name
				page.Items[i].ProviderType = channel.ProviderType
			}
		}
	}
	reply(w, 200, page)
}

// callLogOptions returns searchable dropdown data for the call-log filters:
// tenants, users, API keys, models and channels.
func (s *server) callLogOptions(w http.ResponseWriter, r *http.Request, scopeID int64, platform bool) {
	search := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(search) > 100 {
		s.fail(w, r, billing.ErrInput)
		return
	}
	tenantScope := scopeID
	if platform {
		tenantScope = 0
		if raw := r.URL.Query().Get("tenant_id"); raw != "" {
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || id <= 0 {
				s.fail(w, r, billing.ErrInput)
				return
			}
			tenantScope = id
		}
	}
	options, err := billing.CallLogOptionsFor(r.Context(), s.db, tenantScope, search)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	channels, err := modelhub.ListChannels(r.Context(), s.db)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	channelOptions := []billing.CallLogOption{}
	for _, channel := range channels {
		label := channel.Name
		if label == "" {
			label = channel.Code
		}
		if search != "" && !strings.Contains(strings.ToLower(label+" "+channel.Code), strings.ToLower(search)) {
			continue
		}
		channelOptions = append(channelOptions, billing.CallLogOption{ID: channel.ID, Label: label, SN: channel.Code})
	}
	reply(w, 200, map[string]any{
		"tenants": options.Tenants, "users": options.Users, "api_keys": options.APIKeys,
		"models": options.Models, "channels": channelOptions,
	})
}

// redemptionCodes lists every code for the platform console (all tenants)
// or the tenant's own codes, paginated, with who redeemed each code.
// Unused codes return the full code (decrypted) for copying; redeemed or
// void codes return only the masked hint. Search matches the hint prefix
// or a full code (hashed before comparison).
func (s *server) redemptionCodes(w http.ResponseWriter, r *http.Request, scopeID int64, platform bool) {
	query := r.URL.Query()
	where := []string{"1=1"}
	args := []any{}
	if platform {
		if raw := query.Get("tenant_id"); raw != "" {
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || id <= 0 {
				s.fail(w, r, billing.ErrInput)
				return
			}
			where = append(where, "c.tenant_id=?")
			args = append(args, id)
		}
	} else {
		where = append(where, "c.tenant_id=?")
		args = append(args, scopeID)
	}
	if status := strings.TrimSpace(query.Get("status")); status != "" {
		if status != "unused" && status != "redeemed" && status != "void" {
			s.fail(w, r, billing.ErrInput)
			return
		}
		where = append(where, "c.status=?")
		args = append(args, status)
	}
	if issuer := strings.TrimSpace(query.Get("issuer_type")); issuer != "" {
		if issuer != "platform" && issuer != "tenant" {
			s.fail(w, r, billing.ErrInput)
			return
		}
		where = append(where, "b.issuer_type=?")
		args = append(args, issuer)
	}
	if code := strings.TrimSpace(query.Get("code")); code != "" {
		where = append(where, "(c.code_hint LIKE ? OR c.code_hash=?)")
		args = append(args, strings.ToUpper(code)+"%", hashText(strings.ToUpper(code)))
	}
	for _, bound := range []struct{ param, op string }{{"from", ">="}, {"to", "<="}} {
		raw := query.Get(bound.param)
		if raw == "" {
			continue
		}
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			s.fail(w, r, billing.ErrInput)
			return
		}
		where = append(where, "c.created_at"+bound.op+"?")
		args = append(args, parsed.UTC())
	}
	page, pageSize := 1, 20
	if raw := query.Get("page"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			s.fail(w, r, billing.ErrInput)
			return
		}
		page = n
	}
	if raw := query.Get("page_size"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 200 {
			s.fail(w, r, billing.ErrInput)
			return
		}
		pageSize = n
	}
	condition := strings.Join(where, " AND ")
	var total int64
	if err := s.db.WithContext(r.Context()).Raw(
		`SELECT COUNT(*) FROM redemption_code c JOIN redemption_batch b ON b.tenant_id=c.tenant_id AND b.id=c.batch_id WHERE `+condition,
		args...).Scan(&total).Error; err != nil {
		s.fail(w, r, err)
		return
	}
	var items []map[string]any
	err := s.db.WithContext(r.Context()).Raw(`
		SELECT c.id, c.code_hint, c.code_cipher, b.points, c.tenant_id, t.name AS tenant_name, t.sn AS tenant_sn,
			b.issuer_type, b.issuer_id,
			CASE WHEN b.issuer_type='platform' THEN pa.account ELSE ta.account END AS issuer_account,
			c.batch_id, b.name AS batch_name, c.status,
			c.redeemed_user_id, u.account AS redeemed_user_account,
			c.redeemed_at, c.created_at
		FROM redemption_code c
		JOIN redemption_batch b ON b.tenant_id=c.tenant_id AND b.id=c.batch_id
		JOIN tenant t ON t.id=c.tenant_id
		LEFT JOIN platform_admin pa ON b.issuer_type='platform' AND pa.id=b.issuer_id
		LEFT JOIN tenant_admin ta ON b.issuer_type='tenant' AND ta.tenant_id=c.tenant_id AND ta.id=b.issuer_id
		LEFT JOIN user u ON u.tenant_id=c.tenant_id AND u.id=c.redeemed_user_id
		WHERE `+condition+` ORDER BY c.id DESC LIMIT ? OFFSET ?`,
		append(args, pageSize, (page-1)*pageSize)...).Scan(&items).Error
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if items == nil {
		items = []map[string]any{}
	}
	for _, item := range items {
		cipherText, _ := item["code_cipher"].([]byte)
		delete(item, "code_cipher")
		item["code"] = item["code_hint"]
		if item["status"] == "unused" {
			if plain, err := s.decryptCode(cipherText); err == nil {
				item["code"] = plain
			}
		}
	}
	reply(w, 200, map[string]any{"items": items, "total": total, "page": page, "page_size": pageSize})
}

func (s *server) voidRedemptionCode(w http.ResponseWriter, r *http.Request, scopeID int64, platform bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		s.fail(w, r, billing.ErrInput)
		return
	}
	sql := `UPDATE redemption_code SET status='void' WHERE id=? AND status='unused'`
	args := []any{id}
	if !platform {
		sql += ` AND tenant_id=?`
		args = append(args, scopeID)
	}
	result := s.db.WithContext(r.Context()).Exec(sql, args...)
	if result.Error != nil {
		s.fail(w, r, result.Error)
		return
	}
	if result.RowsAffected == 0 {
		s.fail(w, r, billing.ErrInput)
		return
	}
	w.WriteHeader(204)
}
