//go:build integration

package httpapi_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var adminTokens = map[string]string{}

// adminToken logs in once per host/account/password and caches the session
// token, mirroring the frontend. A failed login returns "" so the caller's
// request is unauthenticated.
func adminToken(t *testing.T, api http.Handler, host, account, password, remote string) string {
	t.Helper()
	key := fmt.Sprintf("%p|%s|%s|%s", api, host, account, password)
	if token, ok := adminTokens[key]; ok {
		return token
	}
	body, _ := json.Marshal(map[string]string{"account": account, "password": password})
	r := httptest.NewRequest("POST", "/v1/admin/login", strings.NewReader(string(body)))
	r.Host = host
	r.RemoteAddr = remote
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.ServeHTTP(w, r)
	if w.Code != 200 {
		return ""
	}
	var login struct{ Token string }
	if err := json.Unmarshal(w.Body.Bytes(), &login); err != nil {
		t.Fatal(err)
	}
	adminTokens[key] = login.Token
	return login.Token
}
