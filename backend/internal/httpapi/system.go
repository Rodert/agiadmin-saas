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
	adminType := "platform_admin"
	if !platform {
		adminType = "tenant_admin"
	}

	pageArgs := func(r *http.Request) (string, int, error) {
		search := strings.TrimSpace(r.URL.Query().Get("q"))
		page := 1
		if raw := r.URL.Query().Get("page"); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed < 1 || parsed > 1000000 {
				return "", 0, identity.ErrInput
			}
			page = parsed
		}
		if len(search) > 300 {
			return "", 0, identity.ErrInput
		}
		return search, page, nil
	}

	list := func(feature, path string, fetch func(*http.Request, system.Scope, string, int) (any, error)) {
		mux.HandleFunc("GET /v1/admin/system/"+path, protect(feature, func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
			search, page, err := pageArgs(r)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			result, err := fetch(r, scope(r), search, page)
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
	list("roles", "roles", func(r *http.Request, sc system.Scope, q string, page int) (any, error) {
		return system.ListRoles(r.Context(), s.db, sc, q, page)
	})
	list("menus", "menus", func(r *http.Request, sc system.Scope, q string, page int) (any, error) {
		return system.ListMenus(r.Context(), s.db, sc, q, page)
	})
	list("departments", "departments", func(r *http.Request, sc system.Scope, q string, page int) (any, error) {
		return system.ListDepartments(r.Context(), s.db, sc, q, page)
	})
	list("posts", "posts", func(r *http.Request, sc system.Scope, q string, page int) (any, error) {
		return system.ListPosts(r.Context(), s.db, sc, q, page)
	})
	list("dicts", "dicts", func(r *http.Request, sc system.Scope, q string, page int) (any, error) {
		return system.ListDictTypes(r.Context(), s.db, sc, q, page)
	})
	list("configs", "configs", func(r *http.Request, sc system.Scope, q string, page int) (any, error) {
		return system.ListConfigs(r.Context(), s.db, sc, q, page)
	})
	list("notices", "notices", func(r *http.Request, sc system.Scope, q string, page int) (any, error) {
		return system.ListNotices(r.Context(), s.db, sc, q, page)
	})
	list("jobs", "jobs", func(r *http.Request, sc system.Scope, q string, page int) (any, error) {
		return system.ListJobs(r.Context(), s.db, sc, q, page)
	})
	list("operation-logs", "operation-logs", func(r *http.Request, sc system.Scope, q string, page int) (any, error) {
		return system.ListOperationLogs(r.Context(), s.db, sc, q, page)
	})
	list("login-logs", "login-logs", func(r *http.Request, sc system.Scope, q string, page int) (any, error) {
		return system.ListLoginLogs(r.Context(), s.db, sc, q, page)
	})
	list("online-users", "online-users", func(r *http.Request, sc system.Scope, _ string, page int) (any, error) {
		return system.ListOnlineUsers(r.Context(), s.db, sc, page)
	})

	mux.HandleFunc("GET /v1/admin/system/codegen", protect("codegen", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
		items, err := system.ListCodegenTables(r.Context(), s.db)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		reply(w, http.StatusOK, items)
	}))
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

	mux.HandleFunc("POST /v1/admin/system/departments", protect("departments-write", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
		var in system.DepartmentInput
		if !s.decode(w, r, &in) {
			return
		}
		if err := system.SaveDepartment(r.Context(), s.db, scope(r), 0, in); err != nil {
			s.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("PUT /v1/admin/system/departments/{id}", protect("departments-write", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
		id, err := parseSystemID(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		var in system.DepartmentInput
		if !s.decode(w, r, &in) {
			return
		}
		if err := system.SaveDepartment(r.Context(), s.db, scope(r), id, in); err != nil {
			s.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	mux.HandleFunc("POST /v1/admin/system/posts", protect("posts-write", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
		var in system.PostInput
		if !s.decode(w, r, &in) {
			return
		}
		if err := system.SavePost(r.Context(), s.db, scope(r), 0, in); err != nil {
			s.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("PUT /v1/admin/system/posts/{id}", protect("posts-write", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
		id, err := parseSystemID(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		var in system.PostInput
		if !s.decode(w, r, &in) {
			return
		}
		if err := system.SavePost(r.Context(), s.db, scope(r), id, in); err != nil {
			s.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	mux.HandleFunc("POST /v1/admin/system/dicts", protect("dicts-write", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
		var in system.DictTypeInput
		if !s.decode(w, r, &in) {
			return
		}
		if err := system.SaveDictType(r.Context(), s.db, scope(r), 0, in); err != nil {
			s.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("PUT /v1/admin/system/dicts/{id}", protect("dicts-write", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
		id, err := parseSystemID(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		var in system.DictTypeInput
		if !s.decode(w, r, &in) {
			return
		}
		if err := system.SaveDictType(r.Context(), s.db, scope(r), id, in); err != nil {
			s.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	mux.HandleFunc("POST /v1/admin/system/configs", protect("configs-write", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
		var in system.ConfigInput
		if !s.decode(w, r, &in) {
			return
		}
		if err := system.SaveConfig(r.Context(), s.db, scope(r), 0, in); err != nil {
			s.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("PUT /v1/admin/system/configs/{id}", protect("configs-write", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
		id, err := parseSystemID(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		var in system.ConfigInput
		if !s.decode(w, r, &in) {
			return
		}
		if err := system.SaveConfig(r.Context(), s.db, scope(r), id, in); err != nil {
			s.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	mux.HandleFunc("POST /v1/admin/system/notices", protect("notices-write", func(w http.ResponseWriter, r *http.Request, _ int64, actor adminActor) {
		var in system.NoticeInput
		if !s.decode(w, r, &in) {
			return
		}
		if err := system.SaveNotice(r.Context(), s.db, scope(r), 0, actor.ID, adminType, in); err != nil {
			s.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("PUT /v1/admin/system/notices/{id}", protect("notices-write", func(w http.ResponseWriter, r *http.Request, _ int64, actor adminActor) {
		id, err := parseSystemID(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		var in system.NoticeInput
		if !s.decode(w, r, &in) {
			return
		}
		if err := system.SaveNotice(r.Context(), s.db, scope(r), id, actor.ID, adminType, in); err != nil {
			s.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	mux.HandleFunc("POST /v1/admin/system/jobs", protect("jobs-write", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
		var in system.JobInput
		if !s.decode(w, r, &in) {
			return
		}
		if err := system.SaveJob(r.Context(), s.db, scope(r), 0, in); err != nil {
			s.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("PUT /v1/admin/system/jobs/{id}", protect("jobs-write", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
		id, err := parseSystemID(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		var in system.JobInput
		if !s.decode(w, r, &in) {
			return
		}
		if err := system.SaveJob(r.Context(), s.db, scope(r), id, in); err != nil {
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
