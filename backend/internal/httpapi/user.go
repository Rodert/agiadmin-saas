package httpapi

import (
	"agiadmin/backend/internal/app"
	"agiadmin/backend/internal/identity"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/redis/go-redis/v9"
	"io"
	"net"
	"net/http"
	"strings"
)

type credentials struct {
	Account    string `json:"account"`
	Password   string `json:"password"`
	InviteCode string `json:"invite_code,omitempty"`
}

// Set the expiry atomically so a process exit cannot leave a permanent limit.
var attempts = redis.NewScript(`
if ARGV[1]=="check" then return tonumber(redis.call("GET",KEYS[1]) or "0")+1 end
local count=redis.call("INCR",KEYS[1])
if count==1 then redis.call("EXPIRE",KEYS[1],60) end
return count`)

func (s *server) allowAttempts(w http.ResponseWriter, r *http.Request, scope int64, action string) bool {
	return s.checkAttempts(w, r, scope, action, "increment")
}

func (s *server) checkAttempts(w http.ResponseWriter, r *http.Request, scope int64, action, mode string) bool {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	key := fmt.Sprintf("agi:auth:%d:%s:%s", scope, action, ip)
	n, err := attempts.Run(r.Context(), s.redis, []string{key}, mode).Int()
	if err != nil {
		s.log.Error("rate_limit_unavailable", "request_id", w.Header().Get("X-Request-ID"), "error", err)
		reply(w, 503, map[string]string{"error": "temporarily_unavailable"})
		return false
	}
	if n > 30 {
		w.Header().Set("Retry-After", "60")
		reply(w, 429, map[string]string{"error": "too_many_requests"})
		return false
	}
	return true
}

func (s *server) credentials(w http.ResponseWriter, r *http.Request) (credentials, bool) {
	if !s.allowAttempts(w, r, site(r).ID, r.URL.Path) {
		return credentials{}, false
	}
	var data credentials
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&data) != nil || !errors.Is(decoder.Decode(&struct{}{}), io.EOF) {
		s.fail(w, r, identity.ErrInput)
		return credentials{}, false
	}
	return data, true
}

func (s *server) register(w http.ResponseWriter, r *http.Request) {
	c, ok := s.credentials(w, r)
	if !ok {
		return
	}
	u, err := identity.Register(r.Context(), s.db, site(r).ID, c.Account, c.Password)
	if err == nil && c.InviteCode != "" {
		var inviter int64
		_ = s.db.WithContext(r.Context()).Raw(`SELECT user_id FROM distribution_relation WHERE tenant_id=? AND invite_code=?`, site(r).ID, c.InviteCode).Scan(&inviter).Error
		if inviter > 0 && inviter != u.ID {
			_ = s.ensureInviteRelation(r.Context(), site(r).ID, u.ID, inviter, true)
		}
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, 201, u)
}
func (s *server) login(w http.ResponseWriter, r *http.Request) {
	c, ok := s.credentials(w, r)
	if !ok {
		return
	}
	raw, expiresAt, err := identity.Login(r.Context(), s.db, s.cfg.TokenKey, site(r).ID, c.Account, c.Password, clientInfo(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, 200, map[string]any{"token": raw, "expires_at": expiresAt})
}

func (s *server) current(r *http.Request) (identity.User, string, error) {
	raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || raw == "" {
		return identity.User{}, "", identity.ErrInvalid
	}
	user, err := identity.Authenticate(r.Context(), s.db, s.cfg.TokenKey, site(r).ID, raw)
	return user, raw, err
}

func (s *server) me(w http.ResponseWriter, r *http.Request) {
	user, _, err := s.current(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	apps, err := app.ForUser(r.Context(), s.db, user.TenantID, user.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, 200, map[string]any{"user": user, "apps": apps})
}
func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	user, raw, err := s.current(r)
	if err == nil {
		err = identity.Logout(r.Context(), s.db, user, raw)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(204)
}

func (s *server) changePassword(w http.ResponseWriter, r *http.Request) {
	user, _, err := s.current(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var body struct {
		CurrentPassword string `json:"current_password"`
		Password        string `json:"password"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil {
		s.fail(w, r, identity.ErrInput)
		return
	}
	if err := identity.ChangeUserPassword(r.Context(), s.db, user.TenantID, user.ID, body.CurrentPassword, body.Password); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(204)
}
