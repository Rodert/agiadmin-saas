package httpapi

import (
	"agiadmin/backend/internal/admin"
	"agiadmin/backend/internal/app"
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
	"agiadmin/backend/internal/modelhub"
	"agiadmin/backend/internal/system"
	"agiadmin/backend/internal/task"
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
type routePrefixKey struct{}

type routeRegistrar interface {
	HandleFunc(string, func(http.ResponseWriter, *http.Request))
}

func (s *server) tenantRoutes(routes routeRegistrar) {
	routes.HandleFunc("GET /v1/site", func(w http.ResponseWriter, r *http.Request) { reply(w, 200, site(r)) })
	routes.HandleFunc("POST /v1/register", s.register)
	routes.HandleFunc("POST /v1/login", s.login)
	routes.HandleFunc("GET /v1/points", s.balance)
	routes.HandleFunc("GET /v1/points/ledger", s.pointLedger)
	routes.HandleFunc("GET /v1/tasks", s.history)
	routes.HandleFunc("GET /v1/tasks/{taskNo}", s.taskDetail)
	routes.HandleFunc("GET /v1/me", s.me)
	routes.HandleFunc("POST /v1/logout", s.logout)
	routes.HandleFunc("POST /v1/change-password", s.changePassword)
	routes.HandleFunc("GET /v1/image-prices", s.imagePrices)
	routes.HandleFunc("POST /v1/image-tasks", s.submitImage)
	s.commerceRoutes(routes)
	s.operations(routes, false)
}

func (s *server) healthRoutes(root routeRegistrar) {
	root.HandleFunc("GET /health/live", func(w http.ResponseWriter, _ *http.Request) { reply(w, 200, map[string]string{"status": "alive"}) })
	root.HandleFunc("GET /health/ready", s.ready)
}

func New(db *gorm.DB, pool *sql.DB, cache *redis.Client, cfg config.Server, log *slog.Logger) http.Handler {
	s := &server{db, pool, cache, cfg, log}
	routes := http.NewServeMux()
	s.tenantRoutes(routes)
	platform := http.NewServeMux()
	s.operations(platform, true)
	root := http.NewServeMux()
	s.healthRoutes(root)
	root.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if tenant.IsPlatformHost(s.cfg.PlatformHost, host) && strings.HasPrefix(r.URL.Path, "/v1/") {
			platform.ServeHTTP(w, r)
			return
		}
		originalPath := r.URL.Path
		tenantSite, path, err := tenant.Resolve(r.Context(), s.db, s.cfg.PlatformHost, r.Host, originalPath)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		prefix := strings.TrimSuffix(originalPath, path)
		ctx := context.WithValue(r.Context(), siteKey{}, tenantSite)
		ctx = context.WithValue(ctx, routePrefixKey{}, prefix)
		scoped := r.Clone(ctx)
		scoped.URL.Path = path
		scoped.URL.RawPath = ""
		routes.ServeHTTP(w, scoped)
	})
	return s.accessLog(root)
}

func site(r *http.Request) tenant.Site { return r.Context().Value(siteKey{}).(tenant.Site) }

func routePrefix(r *http.Request) string {
	prefix, _ := r.Context().Value(routePrefixKey{}).(string)
	return prefix
}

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
	case errors.Is(err, identity.ErrInvalidAccount):
		code, msg = 400, "invalid_account"
	case errors.Is(err, identity.ErrInvalidPassword):
		code, msg = 400, "invalid_password"
	case errors.Is(err, identity.ErrInvalid):
		code, msg = 401, "invalid_credentials"
	case errors.Is(err, tenant.ErrDomainTaken):
		code, msg = 409, "domain_taken"
	case errors.Is(err, tenant.ErrDomainNotBound):
		code, msg = 403, "domain_not_bound"
	case errors.Is(err, modelhub.ErrModelNotPriced):
		code, msg = 403, "model_not_priced"
	case errors.Is(err, modelhub.ErrVideoUnsupported):
		code, msg = 400, "video_not_supported"
	case errors.Is(err, modelhub.ErrSecretMissing):
		code, msg = 400, "channel_secret_missing"
	case errors.Is(err, modelhub.ErrPricingUnavailable):
		code, msg = 502, "upstream_pricing_unavailable"
	case errors.Is(err, modelhub.ErrUpstream):
		code, msg = 502, "upstream_error"
	case errors.Is(err, modelhub.ErrUpstreamUnreach):
		code, msg = 502, "upstream_unreachable"
	case errors.Is(err, billing.ErrConflict), errors.Is(err, tenant.ErrAssigned), errors.Is(err, admin.ErrSelf):
		code, msg = 409, "conflict"
	case errors.Is(err, billing.ErrRateLimited):
		code, msg = 429, "too_many_requests"
	case errors.Is(err, billing.ErrInsufficientBalance):
		code, msg = 409, "insufficient_points"
	case errors.Is(err, modelhub.ErrInput), errors.Is(err, tenant.ErrInvalidDomain):
		code, msg = 400, "invalid_input"
	case errors.Is(err, app.ErrImageNotGranted):
		code, msg = 403, "image_access_required"
	case errors.Is(err, task.ErrConflict):
		code, msg = 409, "idempotency_conflict"
	case errors.Is(err, task.ErrInsufficient):
		code, msg = 409, "insufficient_points"
	case errors.Is(err, task.ErrAppUnavailable):
		code, msg = 403, "image_access_required"
	case errors.Is(err, task.ErrInput):
		code, msg = 400, "invalid_input"
	case errors.Is(err, system.ErrInput):
		code, msg = 400, "invalid_input"
	case errors.Is(err, system.ErrRoleMissing):
		code, msg = 400, "invalid_role"
	case errors.Is(err, system.ErrForbidden):
		code, msg = 403, "forbidden"
	case errors.Is(err, admin.ErrSamePassword), errors.Is(err, identity.ErrSamePassword):
		code, msg = 400, "password_unchanged"
	case errors.Is(err, billing.ErrInput), errors.Is(err, identity.ErrInput), errors.Is(err, tenant.ErrDetails):
		code, msg = 400, "invalid_input"
	case errors.As(err, &mysqlErr) && mysqlErr.Number == 1062:
		code, msg = 409, "already_exists"
	default:
		s.log.Error("request_failed", "request_id", w.Header().Get("X-Request-ID"), "error", err)
	}
	reply(w, code, map[string]string{"error": msg})
}
