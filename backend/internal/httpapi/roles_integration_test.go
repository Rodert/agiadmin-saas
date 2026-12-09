//go:build integration

package httpapi_test

import (
	"agiadmin/backend/internal/config"
	"agiadmin/backend/internal/database"
	"agiadmin/backend/internal/httpapi"
	"agiadmin/backend/internal/tenant"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestCustomAdminRoleIsTenantScopedAndEnforced(t *testing.T) {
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
	const password = "integration-owner"
	a, err := tenant.Create(ctx, db, "role-a-"+suffix, "Role A", "owner", password)
	must(t, err)
	b, err := tenant.Create(ctx, db, "role-b-"+suffix, "Role B", "owner", password)
	must(t, err)
	_, err = pool.Exec("UPDATE tenant_admin SET must_change_password=0 WHERE tenant_id IN (?,?)", a.ID, b.ID)
	must(t, err)
	hostA := a.SN + "." + settings.PlatformHost
	hostB := b.SN + "." + settings.PlatformHost
	roleCode := "limited-" + suffix

	call := func(method, host, path, body, account string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = host
		r.RemoteAddr = "role-test-" + suffix + ":80"
		r.Header.Set("Content-Type", "application/json")
		if account != "" {
			r.Header.Set("Authorization", "Bearer "+adminToken(t, api, host, account, password, r.RemoteAddr))
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s%s got %d want %d: %s", method, host, path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}

	call("POST", hostA, "/v1/admin/system/roles", `{"code":"`+roleCode+`","name":"Overview reader","status":"active","menu_keys":["overview"]}`, "owner", 204)
	call("POST", hostA, "/v1/admin/admins", `{"account":"limited","password":"integration-owner","role":"`+roleCode+`"}`, "owner", 204)
	_, err = pool.Exec("UPDATE tenant_admin SET must_change_password=0 WHERE tenant_id=? AND account='limited'", a.ID)
	must(t, err)

	menu := string(call("GET", hostA, "/v1/admin/tenant/menu", "", "limited", 200))
	if !strings.Contains(menu, `"key":"overview"`) || strings.Contains(menu, `"key":"users"`) {
		t.Fatalf("custom role returned unexpected menu: %s", menu)
	}
	call("GET", hostA, "/v1/admin/overview", "", "limited", 200)
	call("GET", hostA, "/v1/admin/users", "", "limited", 403)

	rolesAtB := string(call("GET", hostB, "/v1/admin/system/roles", "", "owner", 200))
	if strings.Contains(rolesAtB, roleCode) {
		t.Fatalf("tenant B can see tenant A role %q: %s", roleCode, rolesAtB)
	}
	call("GET", hostB, "/v1/admin/tenant/menu", "", "limited", 401)

	var roleID, adminID int64
	must(t, pool.QueryRow("SELECT id FROM sys_role WHERE scope_type='tenant' AND scope_id=? AND code=?", a.ID, roleCode).Scan(&roleID))
	must(t, pool.QueryRow("SELECT id FROM tenant_admin WHERE tenant_id=? AND account='limited'", a.ID).Scan(&adminID))
	path := fmt.Sprintf("/v1/admin/system/roles/%d", roleID)
	roleBody := func(keys ...string) string {
		body := map[string]any{"name": "Overview reader", "code": roleCode, "status": "active"}
		if keys != nil {
			body["menu_keys"] = keys
		}
		data, err := json.Marshal(body)
		must(t, err)
		return string(data)
	}
	options := func(host string) map[string]struct{ ID, ParentID string } {
		var menus []struct {
			ID       string
			ParentID string `json:"parent_id"`
			Key      string `json:"menu_key"`
		}
		must(t, json.Unmarshal(call("GET", host, "/v1/admin/system/menus/options", "", "owner", 200), &menus))
		result := map[string]struct{ ID, ParentID string }{}
		for _, m := range menus {
			result[m.Key] = struct{ ID, ParentID string }{m.ID, m.ParentID}
		}
		return result
	}
	menuA, menuB := options(hostA), options(hostB)
	if menuA["points-adjust"].ParentID != menuA["users"].ID || menuA["users"].ID == "" || menuA["users"].ID == menuB["users"].ID {
		t.Fatal("tenant menu hierarchy was not copied locally")
	}
	if menuA["users"].ParentID != menuA["dir-site"].ID || menuA["dir-site"].ID == "" || menuA["dir-site"].ID == menuB["dir-site"].ID {
		t.Fatal("tenant menu groups were not copied locally")
	}
	call("POST", hostA, "/v1/admin/system/menus", fmt.Sprintf(`{"menu_key":"extra","name":"Extra","parent_id":"%s"}`, menuB["users"].ID), "owner", 400)
	call("POST", hostA, "/v1/admin/system/menus", fmt.Sprintf(`{"menu_key":"extra","name":"Extra","parent_id":"%s"}`, menuA["users"].ID), "owner", 204)
	call("PUT", hostB, path, roleBody("users"), "owner", 404)
	call("PUT", hostA, path, roleBody("users"), "owner", 204)
	call("PUT", hostA, path, roleBody(), "owner", 204)
	call("PUT", hostA, path, roleBody("unknown-key"), "owner", 400)
	call("GET", hostA, "/v1/admin/users", "", "limited", 200)
	call("POST", hostA, "/v1/admin/users", `{}`, "limited", 403)
	call("POST", hostA, "/v1/admin/users/1/points/adjust", `{}`, "limited", 403)
	call("POST", hostA, "/v1/admin/refund-records", `{}`, "limited", 404) // no system refund route
	call("PUT", hostA, path, roleBody("users", "points-adjust", "admins-assign"), "owner", 204)
	var nav struct {
		Items []struct {
			Key      string
			Children []struct{ Key string }
		}
		Permissions []string
	}
	must(t, json.Unmarshal(call("GET", hostA, "/v1/admin/tenant/menu", "", "limited", 200), &nav))
	// users sits under the 站点运营 group; groups without granted pages stay hidden.
	if len(nav.Items) != 1 || nav.Items[0].Key != "dir-site" || len(nav.Items[0].Children) != 1 ||
		nav.Items[0].Children[0].Key != "users" || !slices.Contains(nav.Permissions, "points-adjust") ||
		slices.Contains(nav.Permissions, "dir-site") {
		t.Fatalf("navigation or actions wrong: %+v", nav)
	}
	call("POST", hostA, "/v1/admin/admins", `{"account":"new-owner","password":"integration-owner","role":"owner"}`, "limited", 403)
	call("POST", hostA, "/v1/admin/admins", `{"account":"new-viewer","password":"integration-owner","role":"viewer"}`, "limited", 403)
	call("PUT", hostA, path, roleBody([]string{}...), "owner", 204)
	call("GET", hostA, "/v1/admin/users", "", "limited", 403)
	call("GET", hostA, "/v1/admin/overview", "", "limited", 403)
	call("POST", hostA, "/v1/admin/users/1/points/adjust", `{}`, "limited", 403)
	call("PUT", hostA, fmt.Sprintf("/v1/admin/admins/%d/role", adminID), `{"role":"viewer"}`, "owner", 204)
	call("GET", hostA, "/v1/admin/overview", "", "limited", 200)
	// Disabled or unbound accounts cannot acquire permissions from the old display column.
	_, err = pool.Exec("UPDATE sys_role SET status='disabled' WHERE scope_type='tenant' AND scope_id=? AND code='viewer'", a.ID)
	must(t, err)
	call("GET", hostA, "/v1/admin/tenant/menu", "", "limited", 401)
	_, err = pool.Exec("DELETE FROM sys_admin_role WHERE scope_type='tenant' AND scope_id=? AND admin_id=?", a.ID, adminID)
	must(t, err)
	call("GET", hostA, "/v1/admin/tenant/menu", "", "limited", 401)
}
