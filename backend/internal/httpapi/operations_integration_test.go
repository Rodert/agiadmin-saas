//go:build integration

package httpapi_test

import (
	"agiadmin/backend/internal/billing"
	"agiadmin/backend/internal/config"
	"agiadmin/backend/internal/database"
	"agiadmin/backend/internal/httpapi"
	"agiadmin/backend/internal/identity"
	"agiadmin/backend/internal/system"
	"agiadmin/backend/internal/tenant"
	"context"
	"encoding/json"
	"fmt"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
	"io"
	"log/slog"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestOperatingRules(t *testing.T) {
	ctx := context.Background()
	cfg, err := config.IntegrationDatabase()
	must(t, err)
	pool, err := database.Connect(ctx, cfg)
	must(t, err)
	defer pool.Close()
	db, err := database.ORM(pool, io.Discard)
	must(t, err)
	settings, err := config.ServerConfig()
	must(t, err)
	cache := redis.NewClient(&redis.Options{Addr: settings.RedisAddress, Password: settings.RedisPassword})
	defer cache.Close()
	api := httpapi.New(db, pool, cache, settings, slog.New(slog.NewTextHandler(io.Discard, nil)))
	tag := strconv.FormatInt(time.Now().UnixNano(), 36)
	const pass = "test-owner-password"
	a, err := tenant.Create(ctx, db, "ops-a-"+tag, "A", "owner", pass)
	must(t, err)
	b, err := tenant.Create(ctx, db, "ops-b-"+tag, "B", "owner", pass)
	must(t, err)
	ah, bh, ph := a.SN+"."+settings.PlatformHost, b.SN+"."+settings.PlatformHost, settings.PlatformHost
	account := "ops-" + tag
	hash, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.MinCost)
	must(t, err)
	platformRow, err := pool.Exec("INSERT INTO platform_admin (account,password_hash,role) VALUES (?,?,'owner')", account, hash)
	must(t, err)
	platformID, err := platformRow.LastInsertId()
	must(t, err)
	must(t, system.BindAdminRole(ctx, db, system.PlatformScope(), "platform_admin", platformID, "owner"))
	// Setup accounts simulate administrators who already changed their initial password.
	_, err = pool.Exec("UPDATE tenant_admin SET must_change_password=0 WHERE tenant_id IN (?,?)", a.ID, b.ID)
	must(t, err)
	_, err = pool.Exec("UPDATE platform_admin SET must_change_password=0 WHERE id=?", platformID)
	must(t, err)
	call := func(method, host, path, body, login, token string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = host
		r.Header.Set("Content-Type", "application/json")
		r.RemoteAddr = "test-" + tag + ":80"
		if login != "" {
			r.Header.Set("Authorization", "Bearer "+adminToken(t, api, host, login, pass, r.RemoteAddr))
		}
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s%s got %d want %d: %s", method, host, path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	// Initial passwords force a change before any other admin API works.
	fc, err := tenant.Create(ctx, db, "ops-fc-"+tag, "FC", "owner", pass)
	must(t, err)
	fh := fc.SN + "." + settings.PlatformHost
	if body := call("GET", fh, "/v1/admin/tenant/menu", "", "owner", "", 403); !strings.Contains(string(body), "must_change_password") {
		t.Fatalf("expected must_change_password, got %s", body)
	}
	if body := call("PUT", fh, "/v1/admin/security", `{"current_password":"`+pass+`","password":"`+pass+`"}`, "owner", "", 400); !strings.Contains(string(body), "password_unchanged") {
		t.Fatalf("expected password_unchanged, got %s", body)
	}
	call("PUT", fh, "/v1/admin/security", `{"current_password":"`+pass+`","password":"`+pass+`-changed"}`, "owner", "", 204)
	call("GET", fh, "/v1/admin/tenant/menu", "", "owner", "", 401)
	{
		r := httptest.NewRequest("GET", "/v1/admin/tenant/menu", nil)
		r.Host = fh
		r.RemoteAddr = "test-" + tag + ":80"
		r.Header.Set("Authorization", "Bearer "+adminToken(t, api, fh, "owner", pass+"-changed", r.RemoteAddr))
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("menu after password change got %d: %s", w.Code, w.Body.String())
		}
	}
	readCard := func(host string) billing.Contact {
		var c billing.Contact
		must(t, json.Unmarshal(call("GET", host, "/v1/refund-contact", "", "", "", 200), &c))
		return c
	}
	// Browser entry and protected routes must agree even for direct links.
	platformMenu := "/v1/admin/platform/menu"
	tenantMenu := "/v1/admin/tenant/menu"
	has := func(body []byte, value string, want bool) {
		t.Helper()
		if strings.Contains(string(body), value) != want {
			t.Fatalf("unexpected response for %q: %s", value, body)
		}
	}
	call("GET", ph, platformMenu, "", "", "", 401)
	call("GET", ah, platformMenu, "", "owner", "", 404)
	call("GET", ph, tenantMenu, "", account, "", 404)
	has(call("GET", ph, platformMenu, "", account, "", 200), "pricing", true)
	has(call("GET", ph, fmt.Sprintf("/t/%d/v1/admin/entry", a.ID), "", "", "", 200), `"scope":"tenant"`, true)
	// Scope isolation: tenant token cannot get platform menu/APIs or cross
	// into another tenant; platform token cannot enter a tenant scope.
	tenantToken := adminToken(t, api, ah, "owner", pass, "test-"+tag+":80")
	platformToken := adminToken(t, api, ph, account, pass, "test-"+tag+":80")
	call("GET", ph, platformMenu, "", "", tenantToken, 403)
	call("GET", ph, "/v1/admin/tenants", "", "", tenantToken, 403)
	call("GET", bh, tenantMenu, "", "", tenantToken, 403)
	call("GET", ah, tenantMenu, "", "", platformToken, 403)
	call("GET", ah, "/v1/admin/overview", "", "", platformToken, 403)
	menu := call("GET", ah, tenantMenu, "", "owner", "", 200)
	has(menu, "refund-contact", true)
	has(menu, "image-prices", false)
	call("GET", ah, "/v1/admin/image-prices", "", "owner", "", 403)
	call("PUT", ah, "/v1/admin/image-prices/1", `{"retail_points":"2"}`, "owner", "", 403)
	_, err = pool.Exec("INSERT INTO tenant_admin(tenant_id,account,password_hash,role) VALUES (?,'limited',?,'staff')", a.ID, hash)
	must(t, err)
	call("GET", ah, tenantMenu, "", "limited", "", 401)
	call("PUT", ah, "/v1/admin/refund-contact", "{}", "limited", "", 401)
	old := readCard(ph)
	defer func() { must(t, billing.SetRefundContact(ctx, db, 0, old)) }()
	call("PUT", ph, "/v1/admin/refund-contact", `{"qr_image":"https://images.example/platform.png","wechat":"p"}`, account, "", 204)
	if readCard(ph).Wechat != "p" || readCard(ah).Wechat != "p" {
		t.Fatal("unset tenant should show platform default contact")
	}
	call("PUT", ah, "/v1/admin/refund-contact", `{"wechat":"local"}`, "owner", "", 204)
	if readCard(ah) != (billing.Contact{Wechat: "local"}) || readCard(bh).Wechat != "p" {
		t.Fatal("expected tenant own card and platform default for unset tenant")
	}
	call("PUT", ah, "/v1/admin/refund-contact", `{"qr_image":"https://images.example/new.png"}`, "owner", "", 204)
	if readCard(ah).Wechat != "" || readCard(ah).QRImage == "" {
		t.Fatal("expected only QR")
	}
	call("PUT", ah, "/v1/admin/refund-contact", "{}", "owner", "", 204)
	if readCard(ah).Wechat != "p" {
		t.Fatal("cleared tenant card should fall back to platform default")
	}
	call("PUT", ph, "/v1/admin/refund-contact", "{}", "owner", "", 401)
	ua, err := identity.Register(ctx, db, a.ID, "customer@test.com", pass)
	must(t, err)
	token, _, err := identity.Login(ctx, db, settings.TokenKey, a.ID, "customer@test.com", pass, identity.ClientInfo{IP: "127.0.0.1", UserAgent: "integration-test"})
	must(t, err)
	// A normal adjustment may spend the available amount, but cannot create debt.
	adjustPath := fmt.Sprintf("/v1/admin/users/%d/points/adjust", ua.ID)
	refused := call("POST", ah, adjustPath, `{"request_no":"low-balance","delta":"-1","reason":"test"}`, "owner", "", 409)
	has(refused, "insufficient_points", true)
	var logs int
	must(t, pool.QueryRow("SELECT COUNT(*) FROM point_log WHERE tenant_id=? AND source_no='low-balance'", a.ID).Scan(&logs))
	if logs != 0 {
		t.Fatal("rejected adjustment wrote a ledger entry")
	}
	// A positive credit can repay an existing debt in instalments.
	_, err = pool.Exec("UPDATE user SET available_points=-2 WHERE tenant_id=? AND id=?", a.ID, ua.ID)
	must(t, err)
	for _, credit := range []struct{ no, balance string }{{"partial-credit", "-1"}, {"final-credit", "0"}} {
		doc := fmt.Sprintf(`{"request_no":"%s","delta":"1","reason":"credit"}`, credit.no)
		has(call("POST", ah, adjustPath, doc, "owner", "", 200), credit.balance, true)
	}
	for _, adj := range []struct{ host, path, login, role string }{
		{ph, fmt.Sprintf("/v1/admin/tenants/%d/users/%d/points/adjust", a.ID, ua.ID), account, "platform_admin"},
		{ah, fmt.Sprintf("/v1/admin/users/%d/points/adjust", ua.ID), "owner", "tenant_admin"},
	} {
		body := fmt.Sprintf(`{"request_no":"%s","delta":"1","reason":"audit test"}`, adj.role)
		call("POST", adj.host, adj.path, body, adj.login, "", 200)
		var role string
		must(t, pool.QueryRow("SELECT actor_type FROM point_log WHERE tenant_id=? AND account_id=? AND source_no=?", a.ID, ua.ID, adj.role).Scan(&role))
		if role != adj.role {
			t.Fatalf("expected %s adjustment, got %s", adj.role, role)
		}
	}
	// Administrator directories obey the server-resolved tenant even when ids are known.
	userPath := fmt.Sprintf("/v1/admin/users/%d/status", ua.ID)
	has(call("GET", bh, "/v1/admin/users?q=customer", "", "owner", "", 200), "customer@test.com", false)
	has(call("GET", ah, "/v1/admin/users?q=customer", "", "owner", "", 200), "customer@test.com", true)
	call("PUT", bh, userPath, `{"status":"disabled"}`, "owner", "", 404)
	call("GET", ah, "/v1/admin/tenants", "", "owner", "", 404)
	call("GET", ph, "/v1/admin/users", "", account, "", 404)
	call("PUT", ah, userPath, `{"status":"disabled"}`, "owner", "", 204)
	call("GET", ah, "/v1/me", "", "", token, 401)
	call("PUT", ah, userPath, `{"status":"active"}`, "owner", "", 204)
	call("GET", ah, "/v1/me", "", "", token, 401)
	token, _, err = identity.Login(ctx, db, settings.TokenKey, a.ID, "customer@test.com", pass, identity.ClientInfo{IP: "127.0.0.1", UserAgent: "integration-test"})
	must(t, err)
	call("POST", ah, "/v1/admin/admins", `{"account":"reader","password":"test-owner-password","role":"viewer"}`, "owner", "", 204)
	has(call("GET", ah, tenantMenu, "", "reader", "", 403), "must_change_password", true)
	_, err = pool.Exec("UPDATE tenant_admin SET must_change_password=0 WHERE tenant_id=? AND account='reader'", a.ID)
	must(t, err)
	has(call("GET", ah, tenantMenu, "", "reader", "", 200), "overview", true)
	has(call("GET", ah, tenantMenu, "", "reader", "", 200), "users", false)
	call("GET", ah, "/v1/admin/users", "", "reader", "", 403)
	call("PUT", ah, "/v1/admin/refund-contact", "{}", "reader", "", 403)
	call("GET", bh, tenantMenu, "", "reader", "", 401)
	var ownerID, readerID int64
	must(t, pool.QueryRow("SELECT id FROM tenant_admin WHERE tenant_id=? AND account='owner'", a.ID).Scan(&ownerID))
	must(t, pool.QueryRow("SELECT id FROM tenant_admin WHERE tenant_id=? AND account='reader'", a.ID).Scan(&readerID))
	call("PUT", ah, fmt.Sprintf("/v1/admin/admins/%d/status", ownerID), `{"status":"disabled"}`, "owner", "", 409)
	call("PUT", bh, fmt.Sprintf("/v1/admin/admins/%d/status", readerID), `{"status":"disabled"}`, "owner", "", 404)
	call("PUT", ah, fmt.Sprintf("/v1/admin/admins/%d/status", readerID), `{"status":"disabled"}`, "owner", "", 204)
	call("GET", ah, tenantMenu, "", "reader", "", 401)
	grantPath := "/v1/admin/tenants/" + a.SN + "/image-grant"
	call("PUT", ph, grantPath, `{"granted":true}`, account, "", 204)
	var granted, enabled, memberEnabled bool
	must(t, pool.QueryRow("SELECT granted,enabled FROM tenant_app WHERE tenant_id=? AND app_code='image'", a.ID).Scan(&granted, &enabled))
	must(t, pool.QueryRow("SELECT EXISTS(SELECT 1 FROM membership_plan_app pa JOIN membership_plan p ON p.tenant_id=pa.tenant_id AND p.id=pa.plan_id WHERE p.tenant_id=? AND p.is_default=1 AND pa.app_code='image')", a.ID).Scan(&memberEnabled))
	if !granted || enabled || memberEnabled {
		t.Fatal("platform grant must not activate the tenant app or assign it to members")
	}
	call("PUT", ph, grantPath, `{"granted":false}`, account, "", 204)
	call("PUT", ph, grantPath, `{"granted":true}`, account, "", 204)
	must(t, pool.QueryRow("SELECT granted,enabled FROM tenant_app WHERE tenant_id=? AND app_code='image'", a.ID).Scan(&granted, &enabled))
	if !granted || enabled {
		t.Fatal("regrant must preserve the tenant's disabled state")
	}
	has(call("GET", ah, tenantMenu, "", "owner", "", 200), "image-prices", true)
	settingsPath := "/v1/admin/image-settings"
	imageSettings := call("GET", ah, settingsPath, "", "owner", "", 200)
	has(imageSettings, `"granted":true`, true)
	has(imageSettings, `"enabled":false`, true)
	has(imageSettings, `"default_member_enabled":false`, true)
	call("PUT", ah, settingsPath+"/application", `{"enabled":true}`, "owner", "", 204)
	call("GET", ah, "/v1/me", "", "", token, 200)
	call("PUT", ah, settingsPath+"/default-membership", `{"enabled":true}`, "owner", "", 204)
	has(call("GET", ah, "/v1/me", "", "", token, 200), "image", true)
	call("PUT", ah, settingsPath+"/application", `{"enabled":false}`, "owner", "", 204)
	has(call("GET", ah, "/v1/me", "", "", token, 200), "image", false)
	call("PUT", ah, settingsPath+"/application", `{"enabled":true}`, "owner", "", 204)
	insert := func(q string, args ...any) int64 {
		t.Helper()
		r, e := pool.Exec(q, args...)
		must(t, e)
		id, e := r.LastInsertId()
		must(t, e)
		return id
	}
	channel := insert("INSERT INTO channel (code,provider_type,endpoint,secret_ref) VALUES (?,'test','local','test')", tag)
	spec := insert("INSERT INTO channel_spec (channel_id,app_code,spec_code,public_model,upstream_model) VALUES (?,'image','one',?,?)", channel, "M-"+tag, "M-"+tag)
	insert("INSERT INTO model_price (app_code,public_model,billing_mode,default_supply,default_retail,max_quantity) VALUES ('image',?,'per_image',3,5,4)", "M-"+tag)
	path := fmt.Sprintf("/v1/admin/image-prices/%d", spec)
	call("PUT", ph, path, `{"supply_points":"4","retail_points":"8"}`, account, "", 204)
	call("PUT", ah, path, `{"supply_points":"1","retail_points":"1"}`, "owner", "", 400)
	call("PUT", ah, path, `{"retail_points":"0"}`, "owner", "", 204)
	has(call("GET", ah, tenantMenu, "", "owner", "", 200), "image-prices", true)
	tenantPrices := call("GET", ah, "/v1/admin/image-prices", "", "owner", "", 200)
	has(tenantPrices, "supply_points", false)
	has(tenantPrices, `"retail_points":"0"`, true)
	has(call("GET", ph, "/v1/admin/image-prices", "", account, "", 200), `"supply_points":"4"`, true)
	_, err = pool.Exec("UPDATE tenant_app SET expires_at=UTC_TIMESTAMP(6) WHERE tenant_id=? AND app_code='image'", a.ID)
	must(t, err)
	has(call("GET", ah, tenantMenu, "", "owner", "", 200), "image-prices", false)
	call("PUT", ah, path, `{"retail_points":"2"}`, "owner", "", 403)
	_, err = pool.Exec("UPDATE tenant_app SET expires_at=NULL WHERE tenant_id=? AND app_code='image'", a.ID)
	must(t, err)
	prices := call("GET", ah, "/v1/image-prices", "", "", token, 200)
	var items []billing.ImagePrice
	must(t, json.Unmarshal(prices, &items))
	find := func(items []billing.ImagePrice) string {
		for _, x := range items {
			if x.SpecID == spec {
				return x.Retail
			}
		}
		return ""
	}
	other, err := billing.ImagePrices(ctx, db, b.ID)
	must(t, err)
	if find(items) != "0" || find(other) != "8" || strings.Contains(string(prices), "supply") {
		t.Fatalf("incorrect public quote")
	}
	merchant := insert("INSERT INTO payment_merchant (owner_type,owner_id,channel,merchant_no,credential_ref) VALUES ('platform',0,'test',?,'test')", tag)
	intent := insert("INSERT INTO payment_intent (tenant_id,pay_no,order_type,order_no,merchant_id,channel,amount_minor,expires_at) VALUES (?,?,'recharge',?,?,'test',10000,NOW())", a.ID, tag, tag, merchant)
	receipt := insert("INSERT INTO payment_receipt (tenant_id,channel,merchant_id,transaction_id,intent_id,paid_minor,currency,paid_at,state) VALUES (?,'test',?,?,?,10000,'CNY',NOW(),'confirmed')", a.ID, merchant, tag, intent)
	pkg := insert("INSERT INTO recharge_package (tenant_id,package_code,price_minor,grant_points) VALUES (?,'r',10000,100)", a.ID)
	insert("INSERT INTO recharge_order (tenant_id,user_id,order_no,package_id,price_snapshot,grant_points,settlement_snapshot,amount_minor,receipt_id,state) VALUES (?,?,?,?,JSON_OBJECT(),100,JSON_OBJECT(),10000,?,'paid')", a.ID, ua.ID, tag, pkg, receipt)
	update := func(points, frozen int) {
		t.Helper()
		_, e := pool.Exec("UPDATE user SET available_points=?,frozen_points=? WHERE id=?", points, frozen, ua.ID)
		must(t, e)
	}
	balance := func() string { val, e := billing.UserBalance(ctx, db, a.ID, ua.ID); must(t, e); return val.Available }
	update(12, 0)
	// No system refund: staff record offline refunds in the finance ledger.
	call("POST", ah, "/v1/admin/refund-records", `{}`, "owner", "", 404)
	adjust := fmt.Sprintf(`{"kind":"manual_refund","amount_minor":4000,"points":"100","user_id":%d,"reason":"offline refund","proof_ref":"p1-%s"}`, ua.ID, tag)
	call("POST", ah, "/v1/admin/finance-adjustments", adjust, "owner", "", 201)
	if balance() != "12" {
		t.Fatal("finance adjustment must not move points by itself")
	}
	var adjustments int
	must(t, pool.QueryRow("SELECT COUNT(*) FROM finance_adjustment WHERE tenant_id=? AND proof_ref=?", a.ID, "p1-"+tag).Scan(&adjustments))
	if adjustments != 1 {
		t.Fatalf("expected 1 finance adjustment, got %d", adjustments)
	}
}
