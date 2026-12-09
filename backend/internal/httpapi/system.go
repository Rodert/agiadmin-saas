package httpapi

import (
	"net/http"

	"strconv"
	"strings"

	"agiadmin/backend/internal/identity"
	"agiadmin/backend/internal/system"
)

func (s *server) systemManagement(mux routeRegistrar, platform bool, protect adminGuard) {
	scope := func(r *http.Request) system.Scope {
		if platform {
			return system.PlatformScope()
		}
		return system.TenantScope(site(r).ID)
	}

	pageArgs := func(r *http.Request) (string, int, int, error) {
		search := strings.TrimSpace(r.URL.Query().Get("q"))
		page, pageSize := 1, system.DefaultPageSize
		if raw := r.URL.Query().Get("page"); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed < 1 || parsed > 1000000 {
				return "", 0, 0, identity.ErrInput
			}
			page = parsed
		}
		if raw := r.URL.Query().Get("page_size"); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed < 1 || parsed > system.MaxPageSize {
				return "", 0, 0, identity.ErrInput
			}
			pageSize = parsed
		}
		if len(search) > 300 {
			return "", 0, 0, identity.ErrInput
		}
		return search, page, pageSize, nil
	}

	list := func(feature, path string, fetch func(*http.Request, system.Scope, string, int, int) (any, error)) {
		mux.HandleFunc("GET /v1/admin/system/"+path, protect(feature, func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
			search, page, pageSize, err := pageArgs(r)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			result, err := fetch(r, scope(r), search, page, pageSize)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			reply(w, http.StatusOK, result)
		}))
	}

	mux.HandleFunc("GET /v1/admin/system/roles/options", protect("admins-assign", func(w http.ResponseWriter, r *http.Request, _ int64, actor adminActor) {
		items, err := system.RoleOptions(r.Context(), s.db, scope(r), actor.Access)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		reply(w, http.StatusOK, items)
	}))
	mux.HandleFunc("GET /v1/admin/system/menus/options", protect("roles|menus", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
		items, err := system.MenuOptions(r.Context(), s.db, scope(r))
		if err != nil {
			s.fail(w, r, err)
			return
		}
		reply(w, http.StatusOK, items)
	}))
	list("roles", "roles", func(r *http.Request, sc system.Scope, q string, page, size int) (any, error) {
		return system.ListRoles(r.Context(), s.db, sc, q, page, size)
	})
	list("menus", "menus", func(r *http.Request, sc system.Scope, q string, page, size int) (any, error) {
		return system.ListMenus(r.Context(), s.db, sc, q, page, size)
	})
	list("operation-logs", "operation-logs", func(r *http.Request, sc system.Scope, q string, page, size int) (any, error) {
		return system.ListOperationLogs(r.Context(), s.db, sc, q, page, size)
	})
	list("login-logs", "login-logs", func(r *http.Request, sc system.Scope, q string, page, size int) (any, error) {
		return system.ListLoginLogs(r.Context(), s.db, sc, q, page, size)
	})
	list("online-users", "online-users", func(r *http.Request, sc system.Scope, _ string, page, size int) (any, error) {
		return system.ListOnlineUsers(r.Context(), s.db, sc, page, size)
	})

	mux.HandleFunc("GET /v1/admin/system/monitor", protect("monitor", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
		result, err := system.Monitor(r.Context(), s.db, scope(r))
		if err != nil {
			s.fail(w, r, err)
			return
		}
		pingErr := s.redis.Ping(r.Context()).Err()
		result["redis"] = pingErr == nil
		result["database"] = true
		reply(w, http.StatusOK, result)
	}))

	mux.HandleFunc("POST /v1/admin/system/roles", protect("roles-write", func(w http.ResponseWriter, r *http.Request, _ int64, actor adminActor) {
		var in system.RoleInput
		if !s.decode(w, r, &in) {
			return
		}
		if err := system.SaveRole(r.Context(), s.db, scope(r), 0, in, actor.Access); err != nil {
			s.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("PUT /v1/admin/system/roles/{id}", protect("roles-write", func(w http.ResponseWriter, r *http.Request, _ int64, actor adminActor) {
		id, err := parseSystemID(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		var in system.RoleInput
		if !s.decode(w, r, &in) {
			return
		}
		if err := system.SaveRole(r.Context(), s.db, scope(r), id, in, actor.Access); err != nil {
			s.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	mux.HandleFunc("POST /v1/admin/system/menus", protect("menus-write", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
		var in system.MenuInput
		if !s.decode(w, r, &in) {
			return
		}
		if err := system.SaveMenu(r.Context(), s.db, scope(r), 0, in); err != nil {
			s.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("PUT /v1/admin/system/menus/{id}", protect("menus-write", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
		id, err := parseSystemID(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		var in system.MenuInput
		if !s.decode(w, r, &in) {
			return
		}
		if err := system.SaveMenu(r.Context(), s.db, scope(r), id, in); err != nil {
			s.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	mux.HandleFunc("POST /v1/admin/system/online-users/{id}/revoke", protect("online-users-revoke", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
		id, err := parseSystemID(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		var body struct{}
		if !s.decode(w, r, &body) {
			return
		}
		if err := system.RevokeOnlineSession(r.Context(), s.db, scope(r), id); err != nil {
			s.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
}

func parseSystemID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, identity.ErrInput
	}
	return id, nil
}
