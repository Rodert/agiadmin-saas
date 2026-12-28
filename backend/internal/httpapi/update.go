package httpapi

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// System update routes. Platform administrators get the full one-click
// update flow (proxied to the isolated updater service); tenants only
// see the current version. Every action goes through protect(), so it
// is permission-checked and written to the operation audit log.
func (s *server) updateRoutes(mux routeRegistrar, platform bool, protect func(string, adminHandler) http.HandlerFunc) {
	mux.HandleFunc("GET /v1/admin/version", protect("menu", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
		version := os.Getenv("APP_VERSION")
		if version == "" {
			version = "dev"
		}
		reply(w, http.StatusOK, map[string]string{"version": version})
	}))
	if !platform {
		return
	}
	proxy := func(path string) adminHandler {
		return func(w http.ResponseWriter, r *http.Request, _ int64, actor adminActor) {
			s.proxyUpdater(w, r, path, actor)
		}
	}
	mux.HandleFunc("GET /v1/admin/system-update/status", protect("system-update", proxy("/status")))
	mux.HandleFunc("POST /v1/admin/system-update/check", protect("system-update", proxy("/check")))
	mux.HandleFunc("POST /v1/admin/system-update/pull", protect("system-update", proxy("/pull")))
	mux.HandleFunc("POST /v1/admin/system-update/apply", protect("system-update", proxy("/apply")))
	mux.HandleFunc("POST /v1/admin/system-update/rollback", protect("system-update", proxy("/rollback")))
	mux.HandleFunc("POST /v1/admin/system-update/cancel", protect("system-update", proxy("/cancel")))
}

func (s *server) proxyUpdater(w http.ResponseWriter, r *http.Request, path string, actor adminActor) {
	base := os.Getenv("UPDATER_URL")
	if base == "" {
		base = "http://updater:8090"
	}
	var body io.Reader
	if r.Method == http.MethodPost {
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
		if len(bytes.TrimSpace(raw)) == 0 {
			raw = []byte("{}")
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, strings.TrimSuffix(base, "/")+path, body)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Updater-Token", os.Getenv("UPDATER_TOKEN"))
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		s.log.Error("updater_unreachable", "path", path, "admin_id", actor.ID, "error", err)
		reply(w, http.StatusBadGateway, map[string]string{"error": "更新服务不可用，请确认 updater 容器已启动"})
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if r.Method == http.MethodPost {
		s.log.Info("system_update_action", "path", path, "admin_id", actor.ID, "account", actor.Account, "status", resp.StatusCode)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(raw)
}
