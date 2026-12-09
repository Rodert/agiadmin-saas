package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"agiadmin/backend/internal/billing"
	"agiadmin/backend/internal/moderation"
)

// Platform-only content moderation console: dictionary management and
// the block log. Logic lives in internal/moderation; this file only
// adapts HTTP and permissions. Tenant admins get no moderation routes
// (the dictionary and cross-tenant log are platform-level).
func (s *server) moderationRoutes(mux routeRegistrar, platform bool, protect adminGuard) {
	if !platform {
		return
	}
	mux.HandleFunc("GET /v1/admin/moderation/words", protect("moderation", s.moderationWords))
	mux.HandleFunc("POST /v1/admin/moderation/words", protect("moderation", s.moderationCreateWord))
	mux.HandleFunc("PUT /v1/admin/moderation/words/{id}/status", protect("moderation", s.moderationWordStatus))
	mux.HandleFunc("DELETE /v1/admin/moderation/words/{id}", protect("moderation", s.moderationDeleteWord))
	mux.HandleFunc("GET /v1/admin/moderation/logs", protect("moderation", s.moderationLogs))
}

func moderationPage(r *http.Request) (page, pageSize int, ok bool) {
	parse := func(name string) (int, bool) {
		raw := r.URL.Query().Get(name)
		if raw == "" {
			return 0, true
		}
		value, err := strconv.Atoi(raw)
		return value, err == nil && value >= 0
	}
	page, ok1 := parse("page")
	pageSize, ok2 := parse("page_size")
	return page, pageSize, ok1 && ok2
}

func (s *server) moderationFail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, moderation.ErrInput) {
		s.fail(w, r, billing.ErrInput)
		return
	}
	s.fail(w, r, err)
}

func (s *server) moderationWords(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
	page, pageSize, ok := moderationPage(r)
	if !ok {
		s.fail(w, r, billing.ErrInput)
		return
	}
	result, err := moderation.New(s.db).ListWords(r.Context(), moderation.WordQuery{
		Search:   strings.TrimSpace(r.URL.Query().Get("q")),
		Status:   strings.TrimSpace(r.URL.Query().Get("status")),
		Page:     page,
		PageSize: pageSize,
	})
	if err != nil {
		s.moderationFail(w, r, err)
		return
	}
	reply(w, http.StatusOK, result)
}

func (s *server) moderationCreateWord(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
	var in struct {
		Word     string `json:"word"`
		Category string `json:"category"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	item, err := moderation.New(s.db).CreateWord(r.Context(), in.Word, in.Category)
	if err != nil {
		s.moderationFail(w, r, err)
		return
	}
	reply(w, http.StatusCreated, item)
}

func (s *server) moderationWordStatus(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		s.fail(w, r, billing.ErrInput)
		return
	}
	var in struct {
		Status string `json:"status"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	item, err := moderation.New(s.db).SetWordStatus(r.Context(), id, in.Status)
	if err != nil {
		s.moderationFail(w, r, err)
		return
	}
	reply(w, http.StatusOK, item)
}

func (s *server) moderationDeleteWord(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		s.fail(w, r, billing.ErrInput)
		return
	}
	if err := moderation.New(s.db).DeleteWord(r.Context(), id); err != nil {
		s.moderationFail(w, r, err)
		return
	}
	reply(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *server) moderationLogs(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
	page, pageSize, ok := moderationPage(r)
	if !ok {
		s.fail(w, r, billing.ErrInput)
		return
	}
	parseID := func(name string) (int64, bool) {
		raw := r.URL.Query().Get(name)
		if raw == "" {
			return 0, true
		}
		value, err := strconv.ParseInt(raw, 10, 64)
		return value, err == nil && value >= 0
	}
	tenantID, ok1 := parseID("tenant_id")
	userID, ok2 := parseID("user_id")
	if !ok1 || !ok2 {
		s.fail(w, r, billing.ErrInput)
		return
	}
	result, err := moderation.New(s.db).ListLogs(r.Context(), moderation.LogQuery{
		TenantID: tenantID,
		UserID:   userID,
		Scene:    strings.TrimSpace(r.URL.Query().Get("scene")),
		Word:     strings.TrimSpace(r.URL.Query().Get("word")),
		Page:     page,
		PageSize: pageSize,
	})
	if err != nil {
		s.moderationFail(w, r, err)
		return
	}
	reply(w, http.StatusOK, result)
}

// replyContentBlocked is the shared rejection shape for the chat and
// image entry points: no generation, no freeze, no charge.
func replyContentBlocked(w http.ResponseWriter, result moderation.Result) {
	reply(w, http.StatusBadRequest, map[string]string{
		"error":   "content_blocked",
		"message": result.Reason,
	})
}
