package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"agiadmin/backend/internal/alerting"
	"agiadmin/backend/internal/billing"
	"agiadmin/backend/internal/tenantstorage"
)

// Platform-only operations visibility: alerting snapshot and the
// per-tenant storage/OSS overview. Logic lives in internal/alerting
// and internal/tenantstorage; this file only adapts HTTP, permissions
// and the concrete MySQL/Redis pingers.
func (s *server) alertingRoutes(mux routeRegistrar, platform bool, protect adminGuard) {
	if !platform {
		return
	}
	mux.HandleFunc("GET /v1/admin/alerts/overview", protect("alerts", s.alertsOverview))
	mux.HandleFunc("GET /v1/admin/tenant-storage", protect("tenant-storage", s.tenantStorageList))
}

func (s *server) alertsOverview(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
	opts := alerting.Options{}
	if raw := r.URL.Query().Get("failure_rate_threshold"); raw != "" {
		value, err := strconv.ParseFloat(raw, 64)
		if err != nil || value <= 0 || value > 1 {
			s.fail(w, r, billing.ErrInput)
			return
		}
		opts.FailureRateThreshold = value
	}
	if raw := r.URL.Query().Get("min_samples"); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value <= 0 || value > 100000 {
			s.fail(w, r, billing.ErrInput)
			return
		}
		opts.MinSamples = value
	}
	svc := &alerting.Service{
		DB: s.db,
		PingMySQL: func(ctx context.Context) error {
			if s.pool == nil {
				return errors.New("mysql pool not configured")
			}
			return s.pool.PingContext(ctx)
		},
		PingRedis: func(ctx context.Context) error {
			if s.redis == nil {
				return errors.New("redis client not configured")
			}
			return s.redis.Ping(ctx).Err()
		},
	}
	reply(w, 200, svc.Snapshot(r.Context(), opts))
}

func (s *server) tenantStorageList(w http.ResponseWriter, r *http.Request, _ int64, actor adminActor) {
	query := tenantstorage.Query{
		Search:  strings.TrimSpace(r.URL.Query().Get("q")),
		Reason:  strings.TrimSpace(r.URL.Query().Get("reason")),
		AdminID: actor.ID,
	}
	parse := func(name string, dest *int64) bool {
		raw := r.URL.Query().Get(name)
		if raw == "" {
			return true
		}
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 0 {
			return false
		}
		*dest = value
		return true
	}
	var page, pageSize int64
	if !parse("tenant_id", &query.TenantID) || !parse("page", &page) || !parse("page_size", &pageSize) {
		s.fail(w, r, billing.ErrInput)
		return
	}
	query.Page, query.PageSize = int(page), int(pageSize)
	svc := &tenantstorage.Service{DB: s.db}
	result, err := svc.List(r.Context(), query)
	if errors.Is(err, tenantstorage.ErrInput) {
		s.fail(w, r, billing.ErrInput)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, 200, result)
}
