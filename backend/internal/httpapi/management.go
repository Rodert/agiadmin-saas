package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"agiadmin/backend/internal/admin"
	"agiadmin/backend/internal/app"
	"agiadmin/backend/internal/identity"
	"agiadmin/backend/internal/tenant"
)

type adminActor struct {
	ID           int64
	Role         string
	PasswordHash string
}
type menuItem struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}
type adminHandler func(http.ResponseWriter, *http.Request, int64, adminActor)
type adminGuard func(string, adminHandler) http.HandlerFunc

func (s *server) management(mux *http.ServeMux, platform bool, protect adminGuard) {
	list := func(feature string, fetch func(*http.Request, int64, string, int) (any, error)) {
		mux.HandleFunc("GET /v1/admin/"+feature, protect(feature, func(w http.ResponseWriter, r *http.Request, site int64, _ adminActor) {
			search := strings.TrimSpace(r.URL.Query().Get("q"))
			page := 1
			if raw := r.URL.Query().Get("page"); raw != "" {
				parsed, err := strconv.Atoi(raw)
				if err != nil || parsed < 1 || parsed > 1000000 {
					s.fail(w, r, identity.ErrInput)
					return
				}
				page = parsed
			}
			if len(search) > 300 {
				s.fail(w, r, identity.ErrInput)
				return
			}
			result, err := fetch(r, site, search, page)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			reply(w, 200, result)
		}))
	}
	// Every write records its scope and actor. Request bodies can contain credentials.
	write := func(w http.ResponseWriter, r *http.Request, site int64, actor adminActor, err error) {
		if err != nil {
			s.fail(w, r, err)
			return
		}
		s.log.Info("admin_updated", "scope_id", site, "admin_id", actor.ID, "method", r.Method, "path", r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	}
	status := func(feature string, update func(*http.Request, int64, adminActor, int64, string) error) {
		mux.HandleFunc("PUT /v1/admin/"+feature+"/{id}/status", protect(feature, func(w http.ResponseWriter, r *http.Request, site int64, actor adminActor) {
			id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if err != nil || id < 1 {
				s.fail(w, r, identity.ErrInput)
				return
			}
			var body struct {
				Status string `json:"status"`
			}
			if !s.decode(w, r, &body) {
				return
			}
			write(w, r, site, actor, update(r, site, actor, id, body.Status))
		}))
	}
	mux.HandleFunc("GET /v1/admin/overview", protect("overview", func(w http.ResponseWriter, r *http.Request, site int64, _ adminActor) {
		result, err := admin.Dashboard(r.Context(), s.db, site)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		reply(w, 200, result)
	}))
	list("admins", func(r *http.Request, site int64, q string, n int) (any, error) {
		return admin.Accounts(r.Context(), s.db, site, true, q, n)
	})
	mux.HandleFunc("POST /v1/admin/admins", protect("admins", func(w http.ResponseWriter, r *http.Request, site int64, actor adminActor) {
		var body struct{ Account, Password, Role string }
		if !s.decode(w, r, &body) {
			return
		}
		write(w, r, site, actor, admin.AddAdmin(r.Context(), s.db, site, body.Account, body.Password, body.Role))
	}))
	status("admins", func(r *http.Request, site int64, actor adminActor, id int64, v string) error {
		return admin.SetAdminStatus(r.Context(), s.db, site, actor.ID, id, v)
	})
	mux.HandleFunc("PUT /v1/admin/security", protect("security", func(w http.ResponseWriter, r *http.Request, site int64, actor adminActor) {
		var body struct{ Password string }
		if !s.decode(w, r, &body) {
			return
		}
		_, old, _ := r.BasicAuth()
		write(w, r, site, actor, admin.ChangePassword(r.Context(), s.db, site, actor.ID, old, body.Password))
	}))
	if platform {
		list("tenants", func(r *http.Request, _ int64, q string, n int) (any, error) {
			return admin.Tenants(r.Context(), s.db, q, n)
		})
		mux.HandleFunc("POST /v1/admin/tenants", protect("tenants", func(w http.ResponseWriter, r *http.Request, site int64, actor adminActor) {
			var body struct{ SN, Name, Account, Password string }
			if !s.decode(w, r, &body) {
				return
			}
			if strings.Contains(body.Account, ":") {
				s.fail(w, r, identity.ErrInput)
				return
			}
			_, err := tenant.Create(r.Context(), s.db, strings.TrimSpace(body.SN), strings.TrimSpace(body.Name), strings.TrimSpace(body.Account), body.Password)
			write(w, r, site, actor, err)
		}))
		status("tenants", func(r *http.Request, _ int64, _ adminActor, id int64, v string) error {
			return admin.SetTenantStatus(r.Context(), s.db, id, v)
		})
		mux.HandleFunc("PUT /v1/admin/tenants/{sn}/image-grant", protect("tenants", func(w http.ResponseWriter, r *http.Request, site int64, actor adminActor) {
			var body struct{ Granted *bool }
			if !s.decode(w, r, &body) {
				return
			}
			if body.Granted == nil {
				s.fail(w, r, identity.ErrInput)
				return
			}
			write(w, r, site, actor, app.SetImageGrant(r.Context(), s.db, r.PathValue("sn"), *body.Granted))
		}))
		return
	}
	list("users", func(r *http.Request, site int64, q string, n int) (any, error) {
		return admin.Accounts(r.Context(), s.db, site, false, q, n)
	})
	mux.HandleFunc("POST /v1/admin/users", protect("users", func(w http.ResponseWriter, r *http.Request, site int64, actor adminActor) {
		var body credentials
		if !s.decode(w, r, &body) {
			return
		}
		_, err := identity.Register(r.Context(), s.db, site, body.Account, body.Password)
		write(w, r, site, actor, err)
	}))
	status("users", func(r *http.Request, site int64, _ adminActor, id int64, v string) error {
		return admin.SetUserStatus(r.Context(), s.db, site, id, v)
	})
	mux.HandleFunc("GET /v1/admin/site-settings", protect("site-settings", func(w http.ResponseWriter, r *http.Request, site int64, _ adminActor) {
		brand, err := admin.SiteBrand(r.Context(), s.db, site)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		reply(w, 200, brand)
	}))
	mux.HandleFunc("PUT /v1/admin/site-settings", protect("site-settings", func(w http.ResponseWriter, r *http.Request, site int64, actor adminActor) {
		var brand admin.Brand
		if !s.decode(w, r, &brand) {
			return
		}
		write(w, r, site, actor, admin.SaveBrand(r.Context(), s.db, site, brand))
	}))
}
