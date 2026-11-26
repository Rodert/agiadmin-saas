package httpapi

import (
	"agiadmin/backend/internal/admin"
	"agiadmin/backend/internal/billing"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"agiadmin/backend/internal/config"
	"agiadmin/backend/internal/identity"
	"agiadmin/backend/internal/tenant"
	"agiadmin/backend/migrations"
	driver "github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

type server struct {
	db    *gorm.DB
	pool  *sql.DB
	redis *redis.Client
	cfg   config.Server
	log   *slog.Logger
}
type siteKey struct{}

func New(db *gorm.DB, pool *sql.DB, cache *redis.Client, cfg config.Server, log *slog.Logger) http.Handler {
	s := &server{db, pool, cache, cfg, log}
	routes := http.NewServeMux()
	routes.HandleFunc("GET /v1/site", func(w http.ResponseWriter, r *http.Request) { reply(w, 200, site(r)) })
	routes.HandleFunc("POST /v1/register", s.register)
	routes.HandleFunc("POST /v1/login", s.login)
	routes.HandleFunc("GET /v1/points", s.balance)
	routes.HandleFunc("GET /v1/tasks", s.history)
	routes.HandleFunc("GET /v1/me", s.me)
	routes.HandleFunc("POST /v1/logout", s.logout)
	routes.HandleFunc("GET /v1/image-prices", s.imagePrices)
	s.operations(routes, false)
	platform := http.NewServeMux()
	s.operations(platform, true)
	root := http.NewServeMux()
	root.HandleFunc("GET /health/live", func(w http.ResponseWriter, _ *http.Request) { reply(w, 200, map[string]string{"status": "alive"}) })
	root.HandleFunc("GET /health/ready", s.ready)
	root.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if strings.TrimSuffix(strings.ToLower(host), ".") == s.cfg.PlatformHost && strings.HasPrefix(r.URL.Path, "/v1/") {
			platform.ServeHTTP(w, r)
			return
		}
		tenantSite, path, err := tenant.Resolve(r.Context(), s.db, s.cfg.PlatformHost, r.Host, r.URL.Path)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		scoped := r.Clone(context.WithValue(r.Context(), siteKey{}, tenantSite))
		scoped.URL.Path = path
		scoped.URL.RawPath = ""
		routes.ServeHTTP(w, scoped)
	})
	return s.accessLog(root)
}

func site(r *http.Request) tenant.Site { return r.Context().Value(siteKey{}).(tenant.Site) }

func (s *server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if migrations.Ready(ctx, s.pool) != nil || s.redis.Ping(ctx).Err() != nil {
		reply(w, 503, map[string]string{"status": "unavailable"})
		return
	}
	reply(w, 200, map[string]string{"status": "ready"})
}

type response struct {
	http.ResponseWriter
	status int
}

func (w *response) WriteHeader(code int) { w.status = code; w.ResponseWriter.WriteHeader(code) }

func (s *server) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var nonce [12]byte
		rand.Read(nonce[:])
		id := hex.EncodeToString(nonce[:])
		w.Header().Set("X-Request-ID", id)
		w.Header().Set("Cache-Control", "no-store")
		start := time.Now()
		resp := &response{w, 200}
		next.ServeHTTP(resp, r)
		s.log.Info("http_request", "request_id", id, "method", r.Method, "path", r.URL.Path, "status", resp.status, "duration_ms", time.Since(start).Milliseconds())
	})
}

func reply(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}

func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	code, msg := 500, "internal_error"
	var mysqlErr *driver.MySQLError
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		code, msg = 404, "not_found"
	case errors.Is(err, identity.ErrInvalid):
		code, msg = 401, "invalid_credentials"
	case errors.Is(err, billing.ErrConflict), errors.Is(err, tenant.ErrAssigned), errors.Is(err, admin.ErrSelf):
		code, msg = 409, "conflict"
	case errors.Is(err, billing.ErrInput), errors.Is(err, identity.ErrInput), errors.Is(err, tenant.ErrDetails):
		code, msg = 400, "invalid_input"
	case errors.As(err, &mysqlErr) && mysqlErr.Number == 1062:
		code, msg = 409, "already_exists"
	default:
		s.log.Error("request_failed", "request_id", w.Header().Get("X-Request-ID"), "error", err)
	}
	reply(w, code, map[string]string{"error": msg})
}
