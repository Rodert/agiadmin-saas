package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"agiadmin/backend/internal/billing"
	"agiadmin/backend/internal/tenant"
)

// Platform-admin domain binding: list, bind (platform subdomain generated and
// active at once, custom pending with a TXT challenge), verify and delete.
func (s *server) domainRoutes(mux routeRegistrar, protect adminGuard) {
	mux.HandleFunc("GET /v1/admin/tenants/{tenant}/domains", protect("tenants|commerce", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
		items, err := tenant.ListDomains(r.Context(), s.db, tenantParam(r))
		if err != nil {
			s.fail(w, r, err)
			return
		}
		reply(w, 200, items)
	}))
	mux.HandleFunc("POST /v1/admin/tenants/{tenant}/domains", protect("commerce", func(w http.ResponseWriter, r *http.Request, _ int64, actor adminActor) {
		var in struct {
			Kind string `json:"kind"`
			Host string `json:"host"`
		}
		if !s.decode(w, r, &in) {
			return
		}
		domain, err := tenant.BindDomain(r.Context(), s.db, s.cfg.PlatformHost, tenantParam(r), actor.ID, in.Kind, in.Host)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		s.log.Info("tenant_domain_bound", "tenant_id", domain.TenantID, "domain_id", domain.ID, "kind", domain.Kind, "host", domain.Host, "status", domain.Status)
		reply(w, 201, domain)
	}))
	mux.HandleFunc("POST /v1/admin/domains/{id}/verify", protect("commerce", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			s.fail(w, r, billing.ErrInput)
			return
		}
		var in struct {
			ManualConfirm bool `json:"manual_confirm"`
		}
		if body, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192)); len(body) > 0 {
			_ = json.Unmarshal(body, &in)
		}
		domain, err := tenant.VerifyDomain(r.Context(), s.db, id, in.ManualConfirm, nil)
		if errors.Is(err, tenant.ErrDomainUnverified) {
			reply(w, 409, map[string]string{"error": "domain_verification_failed"})
			return
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		reply(w, 200, domain)
	}))
	mux.HandleFunc("DELETE /v1/admin/domains/{id}", protect("commerce", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			s.fail(w, r, billing.ErrInput)
			return
		}
		if err := tenant.DeleteDomain(r.Context(), s.db, id); err != nil {
			s.fail(w, r, err)
			return
		}
		w.WriteHeader(204)
	}))
}
