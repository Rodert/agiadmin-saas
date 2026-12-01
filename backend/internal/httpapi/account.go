package httpapi

import (
	"agiadmin/backend/internal/billing"
	"agiadmin/backend/internal/task"
	"net/http"
	"strconv"
)

func (s *server) taskDetail(w http.ResponseWriter, r *http.Request) {
	user, _, err := s.current(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	result, err := task.DetailByNo(r.Context(), s.db, user.TenantID, user.ID, r.PathValue("taskNo"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, http.StatusOK, result)
}

func (s *server) balance(w http.ResponseWriter, r *http.Request) {
	user, _, err := s.current(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	result, err := billing.UserBalance(r.Context(), s.db, user.TenantID, user.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, 200, result)
}

func (s *server) pointLedger(w http.ResponseWriter, r *http.Request) {
	user, _, err := s.current(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var cursor int64
	if value := r.URL.Query().Get("before_id"); value != "" {
		cursor, err = strconv.ParseInt(value, 10, 64)
		if err != nil || cursor <= 0 {
			reply(w, 400, map[string]string{"error": "invalid_cursor"})
			return
		}
	}
	result, err := billing.UserPointHistory(r.Context(), s.db, user.TenantID, user.ID, cursor)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, 200, result)
}

func (s *server) history(w http.ResponseWriter, r *http.Request) {
	user, _, err := s.current(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var cursor int64
	if value := r.URL.Query().Get("before_id"); value != "" {
		cursor, err = strconv.ParseInt(value, 10, 64)
		if err != nil || cursor <= 0 {
			reply(w, 400, map[string]string{"error": "invalid_cursor"})
			return
		}
	}
	result, err := task.History(r.Context(), s.db, user.TenantID, user.ID, cursor)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, 200, result)
}
