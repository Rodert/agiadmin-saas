//go:build integration

package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agiadmin/backend/internal/config"
	"agiadmin/backend/internal/database"
	"agiadmin/backend/internal/httpapi"
	"agiadmin/backend/internal/system"
	"agiadmin/backend/internal/tenant"
	"agiadmin/backend/payment"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
)

// Domains, forced binding, token/tenant mismatch, channel aggregation with
// model mapping + failover, and call-detail logs.
func TestDomainsChannelsAndCallLogs(t *testing.T) {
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
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	api := httpapi.New(db, pool, cache, settings, logger)
	prodSettings := settings
	prodSettings.PlatformHost = "saas.example.test"
	prodAPI := httpapi.New(db, pool, cache, prodSettings, logger)

	tag := strconv.FormatInt(time.Now().UnixNano(), 36)
	const passA, passB, passPlatform = "owner-a-password", "owner-b-password", "platform-password"
	a, err := tenant.Create(ctx, db, "dc-a-"+tag, "A", "owner", passA)
	must(t, err)
	b, err := tenant.Create(ctx, db, "dc-b-"+tag, "B", "owner", passB)
	must(t, err)
	c, err := tenant.Create(ctx, db, "dc-c-"+tag, "C", "owner", passA)
	must(t, err)
	d, err := tenant.Create(ctx, db, "dc-d-"+tag, "D", "owner", passA)
	must(t, err)
	account := "dc-" + tag
	hash, err := bcrypt.GenerateFromPassword([]byte(passPlatform), bcrypt.MinCost)
	must(t, err)
	row, err := pool.Exec("INSERT INTO platform_admin (account,password_hash,role,must_change_password) VALUES (?,?,'owner',0)", account, hash)
	must(t, err)
	platformID, err := row.LastInsertId()
	must(t, err)
	must(t, system.BindAdminRole(ctx, db, system.PlatformScope(), "platform_admin", platformID, "owner"))
	_, err = pool.Exec("UPDATE tenant_admin SET must_change_password=0 WHERE tenant_id IN (?,?,?,?)", a.ID, b.ID, c.ID, d.ID)
	must(t, err)

	call := func(handler http.Handler, method, host, path, body, login, password, token string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = host
		r.Header.Set("Content-Type", "application/json")
		r.RemoteAddr = "dc-" + tag + ":80"
		if login != "" {
			r.Header.Set("Authorization", "Bearer "+adminToken(t, handler, host, login, password, r.RemoteAddr))
		}
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s%s got %d want %d: %s", method, host, path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	platform := settings.PlatformHost
	hostA, hostB := a.SN+"."+platform, b.SN+"."+platform
	admin := func(method, path, body string, want int) []byte {
		return call(api, method, platform, path, body, account, passPlatform, "", want)
	}

	// Tenant list starts unbound.
	var tenantPage struct {
		Items []struct {
			SN           string `json:"sn"`
			DomainStatus string `json:"domain_status"`
			PrimaryHost  string `json:"primary_host"`
		} `json:"items"`
	}
	must(t, json.Unmarshal(admin("GET", "/v1/admin/tenants?q="+a.SN, "", 200), &tenantPage))
	if len(tenantPage.Items) != 1 || tenantPage.Items[0].DomainStatus != "unbound" || tenantPage.Items[0].PrimaryHost != "" {
		t.Fatalf("tenant list before binding = %+v", tenantPage.Items)
	}

	// Platform subdomain: generated and active at once.
	var bound struct {
		ID        string `json:"id"`
		Kind      string `json:"kind"`
		Host      string `json:"host"`
		Status    string `json:"status"`
		IsPrimary bool   `json:"is_primary"`
	}
	must(t, json.Unmarshal(admin("POST", fmt.Sprintf("/v1/admin/tenants/%d/domains", a.ID),
		`{"kind":"platform_subdomain"}`, 201), &bound))
	if bound.Kind != "platform_subdomain" || bound.Host != hostA || bound.Status != "active" || !bound.IsPrimary {
		t.Fatalf("platform subdomain = %+v, want host %s active primary", bound, hostA)
	}

	// Custom domain: pending with TXT challenge, then verified active.
	customHost := "shop-" + tag + ".example.com"
	var pending struct {
		ID        string `json:"id"`
		Status    string `json:"status"`
		TXTRecord string `json:"txt_record"`
		TXTValue  string `json:"txt_value"`
	}
	must(t, json.Unmarshal(admin("POST", fmt.Sprintf("/v1/admin/tenants/%d/domains", b.ID),
		`{"kind":"custom","host":"`+customHost+`"}`, 201), &pending))
	if pending.Status != "pending" || pending.TXTRecord != "_agiadmin-verify."+customHost || pending.TXTValue == "" {
		t.Fatalf("custom pending = %+v", pending)
	}
	call(api, "GET", customHost, "/v1/site", "", "", "", "", 404)
	admin("POST", "/v1/admin/domains/"+pending.ID+"/verify", `{"manual_confirm":true}`, 200)
	call(api, "GET", customHost, "/v1/site", "", "", "", "", 200)

	// Global uniqueness: another tenant cannot take the host.
	body := admin("POST", fmt.Sprintf("/v1/admin/tenants/%d/domains", a.ID),
		`{"kind":"custom","host":"`+customHost+`"}`, 409)
	if !strings.Contains(string(body), "domain_taken") {
		t.Fatalf("duplicate domain error = %s", body)
	}
	// List + delete.
	var domains []struct {
		ID     string `json:"id"`
		Kind   string `json:"kind"`
		Status string `json:"status"`
	}
	must(t, json.Unmarshal(admin("GET", fmt.Sprintf("/v1/admin/tenants/%d/domains", b.ID), "", 200), &domains))
	if len(domains) != 1 || domains[0].Kind != "custom" || domains[0].Status != "active" {
		t.Fatalf("domains of B = %+v", domains)
	}
	var extra struct{ ID string }
	must(t, json.Unmarshal(admin("POST", fmt.Sprintf("/v1/admin/tenants/%d/domains", b.ID),
		`{"kind":"platform_subdomain"}`, 201), &extra))
	admin("DELETE", "/v1/admin/domains/"+extra.ID, "", 204)
	must(t, json.Unmarshal(admin("GET", fmt.Sprintf("/v1/admin/tenants/%d/domains", b.ID), "", 200), &domains))
	if len(domains) != 1 {
		t.Fatalf("domains of B after delete = %+v", domains)
	}
	must(t, json.Unmarshal(admin("GET", "/v1/admin/tenants?q="+a.SN, "", 200), &tenantPage))
	if tenantPage.Items[0].DomainStatus != "active" || tenantPage.Items[0].PrimaryHost != hostA {
		t.Fatalf("tenant list after binding = %+v", tenantPage.Items)
	}

	// Forced binding on a non-local platform host (incl. /t/{id} form).
	call(prodAPI, "GET", c.SN+".saas.example.test", "/v1/site", "", "", "", "", 403)
	call(prodAPI, "GET", "saas.example.test", fmt.Sprintf("/t/%d/v1/site", c.ID), "", "", "", "", 403)
	call(prodAPI, "POST", "saas.example.test", fmt.Sprintf("/v1/admin/tenants/%d/domains", c.ID),
		`{"kind":"platform_subdomain"}`, account, passPlatform, "", 201)
	call(prodAPI, "GET", c.SN+".saas.example.test", "/v1/site", "", "", "", "", 200)
	call(prodAPI, "GET", "saas.example.test", fmt.Sprintf("/t/%d/v1/site", c.ID), "", "", "", "", 200)
	// Tenant D binds only a custom domain: path form opens, unbound
	// platform subdomain does not.
	dCustom := "d-" + tag + ".example.com"
	var dPending struct{ ID string }
	must(t, json.Unmarshal(call(prodAPI, "POST", "saas.example.test",
		fmt.Sprintf("/v1/admin/tenants/%d/domains", d.ID),
		`{"kind":"custom","host":"`+dCustom+`"}`, account, passPlatform, "", 201), &dPending))
	call(prodAPI, "POST", "saas.example.test", "/v1/admin/domains/"+dPending.ID+"/verify",
		`{"manual_confirm":true}`, account, passPlatform, "", 200)
	call(prodAPI, "GET", dCustom, "/v1/site", "", "", "", "", 200)
	call(prodAPI, "GET", "saas.example.test", fmt.Sprintf("/t/%d/v1/site", d.ID), "", "", "", "", 200)
	call(prodAPI, "GET", d.SN+".saas.example.test", "/v1/site", "", "", "", "", 403)

	// Token tenant vs domain tenant mismatch: user token, API key, tenant admin.
	const credentials = `{"account":"dc-user@test.com","password":"integration-pass"}`
	call(api, "POST", hostA, "/v1/register", credentials, "", "", "", 201)
	var login struct{ Token string }
	must(t, json.Unmarshal(call(api, "POST", hostA, "/v1/login", credentials, "", "", "", 200), &login))
	call(api, "GET", hostB, "/v1/me", "", "", "", login.Token, 401)
	call(api, "GET", hostB, "/v1/admin/overview", "", "owner", passA, "", 401)
	call(api, "GET", hostA, "/v1/admin/overview", "", "owner", passA, "", 200)
	var keyCreated struct {
		APIKey string `json:"api_key"`
	}
	must(t, json.Unmarshal(call(api, "POST", hostA, "/v1/api-keys", `{"name":"dc"}`, "", "", login.Token, 201), &keyCreated))
	call(api, "GET", hostB, "/v1/models", "", "", "", keyCreated.APIKey, 401)
	call(api, "GET", hostA, "/v1/models", "", "", "", keyCreated.APIKey, 200)

	// Payment callback tenant mismatch is rejected before gateway verify.
	merchant, err := pool.Exec(`INSERT INTO payment_merchant (owner_type,owner_id,channel,merchant_no,credential_ref)
	 VALUES ('tenant',?,'fake',?,'fake')`, a.ID, tag)
	must(t, err)
	merchantID, err := merchant.LastInsertId()
	must(t, err)
	payNo := "dc" + tag
	_, err = pool.Exec(`INSERT INTO payment_intent
	 (tenant_id,pay_no,order_type,order_no,merchant_id,channel,credential_ref,amount_minor,expires_at)
	 VALUES (?,?,'recharge',?,?,'fake','fake',100,DATE_ADD(UTC_TIMESTAMP(6),INTERVAL 1 HOUR))`,
		a.ID, payNo, tag, merchantID)
	must(t, err)
	payService, err := payment.New(db, payment.Options{
		NotifyURL: "https://saas.example.test/v1/payment/notify",
		Gateways:  map[string]payment.Gateway{"fake": fakeGateway{}},
		ResolveCredentials: func(context.Context, string) (payment.Credentials, error) {
			return payment.Credentials{Secret: "x"}, nil
		},
		OnPaid: func(context.Context, payment.PaidReceipt) error { return nil },
	})
	must(t, err)
	form := url.Values{"out_trade_no": {payNo}}
	if err := payService.HandleNotifyForTenant(ctx, b.ID, form); !errors.Is(err, payment.ErrUnverified) {
		t.Fatalf("cross-tenant notify err = %v, want ErrUnverified", err)
	}
	if err := payService.HandleNotifyForTenant(ctx, a.ID, form); err != nil {
		t.Fatalf("same-tenant notify err = %v", err)
	}

	// Channel aggregation: fetch catalog, import with mapping, failover.
	var failFirst atomic.Bool
	var upstreamModel atomic.Value
	upstream := func(fail *atomic.Bool) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/v1/models":
				if r.Header.Get("Authorization") != "Bearer sk-test-secret-1234" {
					w.WriteHeader(401)
					return
				}
				_, _ = w.Write([]byte(`{"data":[{"id":"upstream-x"}]}`))
			case "/v1/chat/completions":
				var payload struct{ Model string }
				_ = json.NewDecoder(r.Body).Decode(&payload)
				upstreamModel.Store(payload.Model)
				if fail != nil && fail.Load() {
					w.WriteHeader(429)
					_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
					return
				}
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"hi"}}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`))
			default:
				http.NotFound(w, r)
			}
		}))
	}
	upstream1 := upstream(&failFirst)
	defer upstream1.Close()
	upstream2 := upstream(nil)
	defer upstream2.Close()

	createChannel := func(code, endpoint string, priority int) int64 {
		body := admin("POST", "/v1/admin/channels", fmt.Sprintf(
			`{"code":%q,"name":%q,"provider_type":"openai","endpoint":%q,"secret_ref":"sk-test-secret-1234","status":"active"}`,
			code, code, endpoint), 201)
		if strings.Contains(string(body), "sk-test-secret-1234") {
			t.Fatalf("channel response leaks secret: %s", body)
		}
		var channel struct {
			ID           string `json:"id"`
			HasSecret    bool   `json:"has_secret"`
			SecretMasked string `json:"secret_masked"`
		}
		must(t, json.Unmarshal(body, &channel))
		if !channel.HasSecret || channel.SecretMasked == "" {
			t.Fatalf("channel secret fields = %+v", channel)
		}
		id, _ := strconv.ParseInt(channel.ID, 10, 64)
		fetched := admin("POST", fmt.Sprintf("/v1/admin/channels/%d/fetch-models", id), `{}`, 200)
		if !strings.Contains(string(fetched), "upstream-x") {
			t.Fatalf("fetch-models = %s", fetched)
		}
		tested := admin("POST", fmt.Sprintf("/v1/admin/channels/%d/test", id), `{}`, 200)
		if !strings.Contains(string(tested), `"ok":true`) {
			t.Fatalf("channel test = %s", tested)
		}
		imported := admin("POST", fmt.Sprintf("/v1/admin/channels/%d/import-models", id), fmt.Sprintf(
			`{"models":[{"model":"pub-x-`+tag+`","upstream_model":"upstream-x","app_code":"chat","priority":%d}]}`,
			priority), 201)
		if !strings.Contains(string(imported), `"upstream_model":"upstream-x"`) {
			t.Fatalf("import-models = %s", imported)
		}
		return id
	}
	channel1 := createChannel("dc-1-"+tag, upstream1.URL, 10)
	channel2 := createChannel("dc-2-"+tag, upstream2.URL, 20)
	// One price per model, shared by both channels: set it in pricing.
	if _, err := pool.Exec("UPDATE model_price SET billing_mode='per_request',default_supply=2,default_retail=3 WHERE app_code='chat' AND public_model=?", "pub-x-"+tag); err != nil {
		t.Fatal(err)
	}

	_, err = pool.Exec("UPDATE tenant SET available_points=1000 WHERE id=?", a.ID)
	must(t, err)
	_, err = pool.Exec("UPDATE user SET available_points=1000 WHERE tenant_id=?", a.ID)
	must(t, err)
	chatBody := `{"model":"pub-x-` + tag + `","messages":[{"role":"user","content":"hello"}]}`
	chat := call(api, "POST", hostA, "/v1/chat/completions", chatBody, "", "", keyCreated.APIKey, 200)
	if !strings.Contains(string(chat), `"points_charged":3`) {
		t.Fatalf("chat response = %s", chat)
	}
	if upstreamModel.Load() != "upstream-x" {
		t.Fatalf("upstream model = %v, want mapped upstream-x", upstreamModel.Load())
	}
	// First channel rate-limits: scheduler fails over to the second.
	failFirst.Store(true)
	call(api, "POST", hostA, "/v1/chat/completions", chatBody, "", "", login.Token, 200)

	// Call detail logs: platform filters, tenant isolation, options.
	var logs struct {
		Total int64 `json:"total"`
		Items []struct {
			ChannelID     string `json:"channel_id"`
			Model         string `json:"model"`
			BillingMode   string `json:"billing_mode"`
			RetailPoints  string `json:"retail_points"`
			SupplyPoints  string `json:"supply_points"`
			Status        string `json:"status"`
			APIKeyID      string `json:"api_key_id"`
			RouteAttempts string `json:"route_attempts"`
		} `json:"items"`
	}
	must(t, json.Unmarshal(admin("GET",
		fmt.Sprintf("/v1/admin/call-logs?model=pub-x-%s&tenant_id=%d&page=1&page_size=10", tag, a.ID), "", 200), &logs))
	if logs.Total != 2 || len(logs.Items) != 2 {
		t.Fatalf("call logs = %+v", logs)
	}
	latest := logs.Items[0]
	if latest.ChannelID != strconv.FormatInt(channel2, 10) || latest.BillingMode != "per_request" ||
		latest.RetailPoints != "3" || latest.SupplyPoints != "2" || latest.Status != "success" ||
		!strings.Contains(latest.RouteAttempts, `"channel_id": `+strconv.FormatInt(channel1, 10)) {
		t.Fatalf("failover call log = %+v", latest)
	}
	if logs.Items[1].APIKeyID == "" {
		t.Fatalf("api key call log missing key id: %+v", logs.Items[1])
	}
	tenantLogs := call(api, "GET", hostB, "/v1/admin/call-logs?model=pub-x-"+tag, "", "owner", passB, "", 200)
	if !strings.Contains(string(tenantLogs), `"total":0`) {
		t.Fatalf("tenant B call logs leak: %s", tenantLogs)
	}
	options := admin("GET", "/v1/admin/call-logs/options?q=pub-x-"+tag, "", 200)
	if !strings.Contains(string(options), "pub-x-"+tag) {
		t.Fatalf("call log options = %s", options)
	}
}

type fakeGateway struct{}

func (fakeGateway) Checkout(context.Context, payment.GatewayOrder, payment.Credentials) (string, error) {
	return "", nil
}
func (fakeGateway) Query(context.Context, payment.GatewayOrder, payment.Credentials) (payment.Trade, error) {
	return payment.Trade{}, nil
}
func (fakeGateway) Verify(_ context.Context, order payment.GatewayOrder, _ payment.Credentials, _ url.Values) (payment.Trade, error) {
	return payment.Trade{PayNo: order.PayNo, TransactionID: "txn-" + order.PayNo, Currency: "CNY", PaidMinor: 100, State: payment.Paid}, nil
}
