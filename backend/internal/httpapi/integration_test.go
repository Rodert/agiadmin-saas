//go:build integration

package httpapi_test

import (
	"agiadmin/backend/internal/app"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"agiadmin/backend/internal/config"
	"agiadmin/backend/internal/database"
	"agiadmin/backend/internal/httpapi"
	"agiadmin/backend/internal/identity"
	"agiadmin/backend/internal/tenant"
	"github.com/redis/go-redis/v9"
)

// Run against a migrated disposable database and Redis. Each run owns two new sites.
func TestTenantBoundary(t *testing.T) {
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
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	siteA, err := tenant.Create(ctx, db, "a-"+suffix, "A", "owner", "integration-owner")
	must(t, err)
	siteB, err := tenant.Create(ctx, db, "b-"+suffix, "B", "owner", "integration-owner")
	must(t, err)
	again, err := tenant.Create(ctx, db, siteA.SN, "A", "owner", "integration-owner")
	must(t, err)
	if again.ID != siteA.ID {
		t.Fatal("provisioning produced a second site")
	}
	hostA := siteA.SN + "." + settings.PlatformHost
	hostB := siteB.SN + "." + settings.PlatformHost
	request := func(method, host, path, body, token string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = host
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
	request("GET", hostA, "/health/ready", "", "", 200)
	var siteAtPath tenant.Site
	must(t, json.Unmarshal(request("GET", settings.PlatformHost, fmt.Sprintf("/t/%d/v1/site", siteB.ID), "", "", 200), &siteAtPath))
	if siteAtPath.ID != siteB.ID {
		t.Fatal("incorrect site for ID path")
	}
	alias := suffix + ".example.test"
	request("GET", alias, "/v1/site", "", "", 404)
	must(t, db.Exec("INSERT INTO tenant_domain (tenant_id,normalized_host,status,verified_at) VALUES (?,?,'active',UTC_TIMESTAMP(6))", siteB.ID, alias).Error)
	var aliasSite tenant.Site
	must(t, json.Unmarshal(request("GET", alias, "/v1/site", "", "", 200), &aliasSite))
	if aliasSite.ID != siteB.ID {
		t.Fatal("incorrect alias ownership")
	}
	request("GET", alias, fmt.Sprintf("/t/%d/v1/site", siteA.ID), "", "", 404)
	const credentials = `{"account":"same-user@test.com","password":"integration-pass"}`
	var userA identity.User
	must(t, json.Unmarshal(request("POST", hostA, "/v1/register", credentials, "", 201), &userA))
	request("POST", hostA, "/v1/register", credentials, "", 409)
	request("POST", hostB, "/v1/register", credentials, "", 201)
	var login struct{ Token string }
	must(t, json.Unmarshal(request("POST", hostA, "/v1/login", credentials, "", 200), &login))
	if login.Token == "" {
		t.Fatal("missing token")
	}
	request("GET", hostB, "/v1/me", "", login.Token, 401)
	var me struct{ Apps []string }
	must(t, json.Unmarshal(request("GET", hostA, "/v1/me", "", login.Token, 200), &me))
	if len(me.Apps) != 1 || me.Apps[0] != "chat" {
		t.Fatal("free membership should include chat by default")
	}
	must(t, app.EnableImage(ctx, db, siteA.SN))
	must(t, app.EnableImage(ctx, db, siteA.SN))
	must(t, json.Unmarshal(request("GET", hostA, "/v1/me", "", login.Token, 200), &me))
	if len(me.Apps) != 2 || me.Apps[0] != "chat" || me.Apps[1] != "image" {
		t.Fatal("missing explicit application grant")
	}
	must(t, db.Exec("UPDATE user SET available_points=-2 WHERE tenant_id=? AND id=?", siteA.ID, userA.ID).Error)
	var balance struct {
		Available string `json:"available_points"`
	}
	must(t, json.Unmarshal(request("GET", hostA, "/v1/points", "", login.Token, 200), &balance))
	if balance.Available != "-2" {
		t.Fatalf("unexpected balance %q", balance.Available)
	}
	if db.Exec("UPDATE tenant SET available_points=-1 WHERE id=?", siteA.ID).Error == nil {
		t.Fatal("accepted negative supply balance")
	}
	if db.Exec("INSERT INTO ai_task (task_no,tenant_id,user_id,app_code,operation) VALUES (?,?,?,'image','generate')", suffix, siteB.ID, userA.ID).Error == nil {
		t.Fatal("accepted cross-tenant task")
	}
	must(t, app.EnableImage(ctx, db, siteB.SN))
	if db.Exec("INSERT INTO ai_task (task_no,tenant_id,user_id,app_code,operation) VALUES (?,?,?,'image','generate')", suffix, siteB.ID, userA.ID).Error == nil {
		t.Fatal("accepted cross-tenant owner")
	}
	must(t, db.Exec("INSERT INTO ai_task (task_no,tenant_id,user_id,app_code,operation) VALUES (?,?,?,'image','generate')", suffix, siteA.ID, userA.ID).Error)
	if !strings.Contains(string(request("GET", hostA, "/v1/tasks", "", login.Token, 200)), suffix) {
		t.Fatal("missing user's task")
	}
	request("POST", hostA, "/v1/logout", "", login.Token, 204)
	request("GET", hostA, "/v1/me", "", login.Token, 401)
	for i := 0; i < 30; i++ {
		r := httptest.NewRequest(http.MethodPost, "/v1/login", strings.NewReader("invalid"))
		r.Host = hostB
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != 400 {
			t.Fatalf("request %d rate-limited early: %d", i, w.Code)
		}
	}
	request("POST", hostB, "/v1/login", credentials, "", 429)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
