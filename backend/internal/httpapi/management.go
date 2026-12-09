package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"agiadmin/backend/internal/admin"
	"agiadmin/backend/internal/app"
	"agiadmin/backend/internal/billing"
	"agiadmin/backend/internal/identity"
	"agiadmin/backend/internal/system"
	"agiadmin/backend/internal/tenant"
)

type adminActor struct {
	ID                 int64
	Account            string
	Access             system.Access `gorm:"-"`
	PasswordHash       string
	MustChangePassword bool
}
type adminHandler func(http.ResponseWriter, *http.Request, int64, adminActor)
type adminGuard func(string, adminHandler) http.HandlerFunc

func (s *server) management(mux routeRegistrar, platform bool, protect adminGuard) {
	list := func(feature string, fetch func(*http.Request, int64, string, int, int) (any, error)) {
		mux.HandleFunc("GET /v1/admin/"+feature, protect(feature, func(w http.ResponseWriter, r *http.Request, site int64, _ adminActor) {
			search := strings.TrimSpace(r.URL.Query().Get("q"))
			page, pageSize := 1, admin.DefaultPageSize
			if raw := r.URL.Query().Get("page"); raw != "" {
				parsed, err := strconv.Atoi(raw)
				if err != nil || parsed < 1 || parsed > 1000000 {
					s.fail(w, r, identity.ErrInput)
					return
				}
				page = parsed
			}
			if raw := r.URL.Query().Get("page_size"); raw != "" {
				parsed, err := strconv.Atoi(raw)
				if err != nil || parsed < 1 || parsed > admin.MaxPageSize {
					s.fail(w, r, identity.ErrInput)
					return
				}
				pageSize = parsed
			}
			if len(search) > 300 {
				s.fail(w, r, identity.ErrInput)
				return
			}
			result, err := fetch(r, site, search, page, pageSize)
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
		mux.HandleFunc("PUT /v1/admin/"+feature+"/{id}/status", protect(feature+"-status", func(w http.ResponseWriter, r *http.Request, site int64, actor adminActor) {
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
	list("admins", func(r *http.Request, site int64, q string, n, size int) (any, error) {
		return admin.Accounts(r.Context(), s.db, site, true, q, n, size)
	})
	mux.HandleFunc("POST /v1/admin/admins", protect("admins-assign", func(w http.ResponseWriter, r *http.Request, site int64, actor adminActor) {
		var body struct{ Account, Password, Role string }
		if !s.decode(w, r, &body) {
			return
		}
		write(w, r, site, actor, admin.AddAdmin(r.Context(), s.db, site, body.Account, body.Password, body.Role, actor.Access))
	}))
	mux.HandleFunc("PUT /v1/admin/admins/{id}/role", protect("admins-assign", func(w http.ResponseWriter, r *http.Request, site int64, actor adminActor) {
		id, err := parseSystemID(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		var in struct {
			Role string `json:"role"`
		}
		if !s.decode(w, r, &in) {
			return
		}
		write(w, r, site, actor, admin.ChangeRole(r.Context(), s.db, site, actor.ID, id, in.Role, actor.Access))
	}))
	status("admins", func(r *http.Request, site int64, actor adminActor, id int64, v string) error {
		return admin.SetAdminStatus(r.Context(), s.db, site, actor.ID, id, v)
	})
	mux.HandleFunc("PUT /v1/admin/security", protect("security", func(w http.ResponseWriter, r *http.Request, site int64, actor adminActor) {
		var body struct {
			CurrentPassword string `json:"current_password"`
			Password        string `json:"password"`
		}
		if !s.decode(w, r, &body) {
			return
		}
		write(w, r, site, actor, admin.ChangePassword(r.Context(), s.db, site, actor.ID, body.CurrentPassword, body.Password))
	}))
	if platform {
		list("tenants", func(r *http.Request, _ int64, q string, n, size int) (any, error) {
			return admin.Tenants(r.Context(), s.db, q, n, size)
		})
		mux.HandleFunc("POST /v1/admin/tenants", protect("tenants-create", func(w http.ResponseWriter, r *http.Request, site int64, actor adminActor) {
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
		mux.HandleFunc("POST /v1/admin/tenants/{tenant}/users/{user}/points/adjust", protect("points-adjust", func(w http.ResponseWriter, r *http.Request, site int64, actor adminActor) {
			tenantID, userID, err := parsePair(r.PathValue("tenant"), r.PathValue("user"))
			if err != nil {
				s.fail(w, r, identity.ErrInput)
				return
			}
			var in billing.PointAdjustment
			if !s.decode(w, r, &in) {
				return
			}
			result, err := billing.AdjustUserPoints(r.Context(), s.db, tenantID, userID, actor.ID, "platform_admin", in)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			s.log.Info("user_points_adjusted", "tenant_id", tenantID, "user_id", userID, "admin_id", actor.ID, "request_no", result.RequestNo)
			reply(w, http.StatusOK, result)
		}))
		mux.HandleFunc("PUT /v1/admin/tenants/{sn}/image-grant", protect("tenants-image-grant", func(w http.ResponseWriter, r *http.Request, site int64, actor adminActor) {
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
	list("users", func(r *http.Request, site int64, q string, n, size int) (any, error) {
		return admin.Accounts(r.Context(), s.db, site, false, q, n, size)
	})
	mux.HandleFunc("POST /v1/admin/users", protect("users-create", func(w http.ResponseWriter, r *http.Request, site int64, actor adminActor) {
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
	mux.HandleFunc("POST /v1/admin/users/{user}/points/adjust", protect("points-adjust", func(w http.ResponseWriter, r *http.Request, site int64, actor adminActor) {
		userID, err := strconv.ParseInt(r.PathValue("user"), 10, 64)
		if err != nil || userID <= 0 {
			s.fail(w, r, identity.ErrInput)
			return
		}
		var in billing.PointAdjustment
		if !s.decode(w, r, &in) {
			return
		}
		result, err := billing.AdjustUserPoints(r.Context(), s.db, site, userID, actor.ID, "tenant_admin", in)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		s.log.Info("user_points_adjusted", "tenant_id", site, "user_id", userID, "admin_id", actor.ID, "request_no", result.RequestNo)
		reply(w, http.StatusOK, result)
	}))
	mux.HandleFunc("GET /v1/admin/site-settings", protect("site-settings", func(w http.ResponseWriter, r *http.Request, site int64, _ adminActor) {
		brand, err := admin.SiteBrand(r.Context(), s.db, site)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		reply(w, 200, brand)
	}))
	mux.HandleFunc("PUT /v1/admin/site-settings", protect("site-settings-write", func(w http.ResponseWriter, r *http.Request, site int64, actor adminActor) {
		var brand admin.Brand
		if !s.decode(w, r, &brand) {
			return
		}
		write(w, r, site, actor, admin.SaveBrand(r.Context(), s.db, site, brand))
	}))
}

func parsePair(first, second string) (int64, int64, error) {
	a, err := strconv.ParseInt(first, 10, 64)
	if err != nil || a <= 0 {
		return 0, 0, identity.ErrInput
	}
	b, err := strconv.ParseInt(second, 10, 64)
	if err != nil || b <= 0 {
		return 0, 0, identity.ErrInput
	}
	return a, b, nil
}
