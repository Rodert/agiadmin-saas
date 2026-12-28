package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"agiadmin/backend/internal/app"
	"agiadmin/backend/internal/billing"
	"agiadmin/backend/internal/identity"
	"agiadmin/backend/internal/modelhub"
	"agiadmin/backend/internal/system"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// Platform operations run on the platform root. Tenant operations use the
// verified tenant route, including the /t/{id}/ form.
func (s *server) operations(mux routeRegistrar, platform bool) {
	scope := func(r *http.Request) int64 {
		if platform {
			return 0
		}
		return site(r).ID
	}
	mux.HandleFunc("GET /v1/refund-contact", func(w http.ResponseWriter, r *http.Request) {
		card, err := billing.RefundContact(r.Context(), s.db, scope(r))
		if err != nil {
			s.fail(w, r, err)
			return
		}
		reply(w, 200, card)
	})
	area := "tenant"
	if platform {
		area = "platform"
		mux.HandleFunc("POST /v1/payment/notify", s.paymentNotifyPlatform)
		mux.HandleFunc("GET /v1/payment/notify", s.paymentNotifyPlatform)
	}
	mux.HandleFunc("GET /v1/admin/entry", func(w http.ResponseWriter, r *http.Request) {
		name := "平台后台"
		if !platform {
			name = site(r).Name
		}
		reply(w, 200, map[string]string{"scope": area, "name": name})
	})

	// Admin login issues a per-device session token (auth_session row with
	// IP + full User-Agent); force-offline revokes that row.
	mux.HandleFunc("POST /v1/admin/login", func(w http.ResponseWriter, r *http.Request) {
		scopeID := scope(r)
		systemScope := system.PlatformScope()
		adminType := "platform_admin"
		if !platform {
			systemScope = system.TenantScope(scopeID)
			adminType = "tenant_admin"
		}
		if !s.allowAttempts(w, r, scopeID, "admin") {
			return
		}
		var body struct {
			Account  string `json:"account"`
			Password string `json:"password"`
		}
		if !s.decode(w, r, &body) {
			return
		}
		query := s.db.WithContext(r.Context()).Table("platform_admin")
		if !platform {
			query = s.db.WithContext(r.Context()).Table("tenant_admin").Where("tenant_id=?", scopeID)
		}
		var actor adminActor
		err := query.Where("account=? AND status='active'", body.Account).Take(&actor).Error
		if err == gorm.ErrRecordNotFound || (err == nil && bcrypt.CompareHashAndPassword([]byte(actor.PasswordHash), []byte(body.Password)) != nil) {
			s.recordAdminLogin(r, systemScope, adminType, 0, body.Account, false, "invalid credentials")
			s.fail(w, r, identity.ErrInvalid)
			return
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		token, expiresAt, err := identity.IssueAdminSession(r.Context(), s.db, s.cfg.TokenKey, scopeID, adminType, actor.ID, clientInfo(r))
		if err != nil {
			s.fail(w, r, err)
			return
		}
		s.recordAdminLogin(r, systemScope, adminType, actor.ID, actor.Account, true, "success")
		reply(w, 200, map[string]any{"token": token, "must_change_password": actor.MustChangePassword, "expires_at": expiresAt})
	})

	protect := func(feature string, handler adminHandler) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			scopeID := scope(r)
			systemScope := system.PlatformScope()
			adminType := "platform_admin"
			if !platform {
				systemScope = system.TenantScope(scopeID)
				adminType = "tenant_admin"
			}
			raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || raw == "" {
				s.fail(w, r, identity.ErrInvalid)
				return
			}
			tenantID, principalType, principalID, err := identity.ParseAdminToken(s.cfg.TokenKey, raw)
			if err != nil {
				s.fail(w, r, identity.ErrInvalid)
				return
			}
			active, err := identity.AdminSessionActive(r.Context(), s.db, tenantID, principalType, principalID, raw)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			if !active {
				s.fail(w, r, identity.ErrInvalid)
				return
			}
			// Scope is forced by token identity + host: a tenant token can
			// never reach platform menus/APIs, a platform token cannot enter
			// a tenant scope, and tenant tokens cannot cross tenants.
			if tenantID != scopeID || principalType != adminType {
				reply(w, 403, map[string]string{"error": "forbidden"})
				return
			}
			query := s.db.WithContext(r.Context()).Table("platform_admin")
			if !platform {
				query = s.db.WithContext(r.Context()).Table("tenant_admin").Where("tenant_id=?", scopeID)
			}
			var actor adminActor
			err = query.Where("id=? AND status='active'", principalID).Take(&actor).Error
			if err == gorm.ErrRecordNotFound {
				s.fail(w, r, identity.ErrInvalid)
				return
			}
			if err != nil {
				s.fail(w, r, err)
				return
			}
			access, err := system.LoadAccess(r.Context(), s.db, systemScope, adminType, actor.ID)
			if err != nil {
				if errors.Is(err, system.ErrRoleMissing) {
					s.fail(w, r, identity.ErrInvalid)
					return
				}
				s.fail(w, r, err)
				return
			}
			actor.Access = access
			if actor.MustChangePassword && feature != "security" {
				reply(w, 403, map[string]string{"error": "must_change_password"})
				return
			}
			allowed := feature == "menu" || feature == "security"
			for _, key := range strings.Split(feature, "|") {
				allowed = allowed || slices.Contains(access.Permissions, key)
			}
			if !allowed {
				reply(w, 403, map[string]string{"error": "forbidden"})
				return
			}
			media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if r.Method != http.MethodGet && media != "application/json" {
				reply(w, 415, map[string]string{"error": "json_required"})
				return
			}
			if isImagePermission(feature) {
				allowed, err := app.ImageGranted(r.Context(), s.db, scopeID)
				if err != nil {
					s.fail(w, r, err)
					return
				}
				if !allowed {
					reply(w, 403, map[string]string{"error": "image_access_required"})
					return
				}
			}
			started := time.Now()
			aw := &auditResponseWriter{ResponseWriter: w, status: http.StatusOK}
			defer func() {
				s.recordOperation(r, systemScope, adminType, actor, feature, aw.status, time.Since(started))
			}()
			handler(aw, r, scopeID, actor)
		}
	}
	mux.HandleFunc("POST /v1/admin/logout", protect("security", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
		raw, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if err := identity.RevokeSessionByToken(r.Context(), s.db, raw); err != nil {
			s.fail(w, r, err)
			return
		}
		w.WriteHeader(204)
	}))
	s.updateRoutes(mux, platform, protect)
	s.extendedAdmin(mux, platform, protect)
	s.alertingRoutes(mux, platform, protect)
	s.storageRoutes(mux, platform, protect)
	s.moderationRoutes(mux, platform, protect)
	s.management(mux, platform, protect)
	s.systemManagement(mux, platform, protect)
	mux.HandleFunc("GET /v1/admin/"+area+"/menu", protect("menu", func(w http.ResponseWriter, r *http.Request, scopeID int64, actor adminActor) {
		items := actor.Access.Items
		permissions := actor.Access.Permissions
		if !platform {
			granted, err := app.ImageGranted(r.Context(), s.db, scopeID)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			if !granted {
				items = filterMenuItems(items, func(key string) bool { return !isImagePermission(key) })
				permissions = slices.DeleteFunc(permissions, isImagePermission)
			}
		}
		reply(w, 200, map[string]any{"scope": area, "role": actor.Access.Roles[0], "items": menuTree(items), "permissions": permissions})
	}))
	if platform {
		// 模型枚举目录只读查看（枚举在 modelhub/catalog.go 维护，后台不编辑）。
		mux.HandleFunc("GET /v1/admin/model-catalog", protect("model-catalog", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
			reply(w, http.StatusOK, modelhub.ModelCatalog())
		}))
		mux.HandleFunc("GET /v1/admin/channels", protect("channels", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
			items, err := modelhub.ListChannels(r.Context(), s.db)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			reply(w, http.StatusOK, items)
		}))
		mux.HandleFunc("POST /v1/admin/channels", protect("channels-write", func(w http.ResponseWriter, r *http.Request, _ int64, actor adminActor) {
			var in modelhub.ChannelInput
			if !s.decode(w, r, &in) {
				return
			}
			item, err := modelhub.SaveChannel(r.Context(), s.db, 0, in)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			s.log.Info("provider_channel_created", "admin_id", actor.ID, "channel_id", item.ID, "code", item.Code)
			reply(w, http.StatusCreated, item)
		}))
		mux.HandleFunc("PUT /v1/admin/channels/{id}", protect("channels-write", func(w http.ResponseWriter, r *http.Request, _ int64, actor adminActor) {
			id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if err != nil || id <= 0 {
				s.fail(w, r, billing.ErrInput)
				return
			}
			var in modelhub.ChannelInput
			if !s.decode(w, r, &in) {
				return
			}
			item, err := modelhub.SaveChannel(r.Context(), s.db, id, in)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			s.log.Info("provider_channel_updated", "admin_id", actor.ID, "channel_id", item.ID, "code", item.Code)
			reply(w, http.StatusOK, item)
		}))
		mux.HandleFunc("GET /v1/admin/channels/{channel}/specs", protect("channels", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
			channelID, err := strconv.ParseInt(r.PathValue("channel"), 10, 64)
			if err != nil || channelID <= 0 {
				s.fail(w, r, billing.ErrInput)
				return
			}
			items, err := modelhub.ListSpecs(r.Context(), s.db, channelID)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			reply(w, http.StatusOK, items)
		}))
		mux.HandleFunc("POST /v1/admin/channels/{channel}/specs", protect("channels-write", func(w http.ResponseWriter, r *http.Request, _ int64, actor adminActor) {
			channelID, err := strconv.ParseInt(r.PathValue("channel"), 10, 64)
			if err != nil || channelID <= 0 {
				s.fail(w, r, billing.ErrInput)
				return
			}
			var in modelhub.SpecInput
			if !s.decode(w, r, &in) {
				return
			}
			item, err := modelhub.SaveSpec(r.Context(), s.db, channelID, 0, in)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			s.log.Info("provider_spec_created", "admin_id", actor.ID, "channel_id", channelID, "spec_id", item.ID)
			reply(w, http.StatusCreated, item)
		}))
		mux.HandleFunc("PUT /v1/admin/channels/{channel}/specs/{id}", protect("channels-write", func(w http.ResponseWriter, r *http.Request, _ int64, actor adminActor) {
			channelID, channelErr := strconv.ParseInt(r.PathValue("channel"), 10, 64)
			id, idErr := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if channelErr != nil || channelID <= 0 || idErr != nil || id <= 0 {
				s.fail(w, r, billing.ErrInput)
				return
			}
			var in modelhub.SpecInput
			if !s.decode(w, r, &in) {
				return
			}
			item, err := modelhub.SaveSpec(r.Context(), s.db, channelID, id, in)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			s.log.Info("provider_spec_updated", "admin_id", actor.ID, "channel_id", channelID, "spec_id", item.ID)
			reply(w, http.StatusOK, item)
		}))
		mux.HandleFunc("POST /v1/admin/channels/{id}/fetch-models", protect("channels-write", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
			id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if err != nil || id <= 0 {
				s.fail(w, r, billing.ErrInput)
				return
			}
			var in modelhub.FetchOptions
			if !s.decodeOptional(w, r, &in) {
				return
			}
			models, err := modelhub.FetchModels(r.Context(), s.db, id, in)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			ids := make([]string, 0, len(models))
			for _, model := range models {
				ids = append(ids, model.ID)
			}
			reply(w, http.StatusOK, map[string]any{"models": models, "model_ids": ids, "count": len(models)})
		}))
		mux.HandleFunc("POST /v1/admin/channels/{id}/import-models", protect("channels-write", func(w http.ResponseWriter, r *http.Request, _ int64, actor adminActor) {
			id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if err != nil || id <= 0 {
				s.fail(w, r, billing.ErrInput)
				return
			}
			var in struct {
				Models []modelhub.SpecInput `json:"models"`
			}
			if !s.decodeLarge(w, r, &in) {
				return
			}
			items, err := modelhub.ImportModels(r.Context(), s.db, id, in.Models)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			s.log.Info("provider_models_imported", "admin_id", actor.ID, "channel_id", id, "count", len(items))
			reply(w, http.StatusCreated, map[string]any{"items": items, "count": len(items)})
		}))
		mux.HandleFunc("POST /v1/admin/channels/{id}/sync-pricing/preview", protect("pricing-write", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
			id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if err != nil || id <= 0 {
				s.fail(w, r, billing.ErrInput)
				return
			}
			preview, err := modelhub.PreviewUpstreamPricing(r.Context(), s.db, id)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			reply(w, http.StatusOK, preview)
		}))
		mux.HandleFunc("POST /v1/admin/channels/{id}/sync-pricing/apply", protect("pricing-write", func(w http.ResponseWriter, r *http.Request, _ int64, actor adminActor) {
			id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if err != nil || id <= 0 {
				s.fail(w, r, billing.ErrInput)
				return
			}
			var in struct {
				SpecIDs []string `json:"spec_ids"`
			}
			if !s.decode(w, r, &in) {
				return
			}
			applied, err := modelhub.ApplyUpstreamPricing(r.Context(), s.db, id, in.SpecIDs)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			s.log.Info("provider_pricing_synced", "admin_id", actor.ID, "channel_id", id, "count", applied)
			reply(w, http.StatusOK, map[string]any{"applied": applied})
		}))
		mux.HandleFunc("POST /v1/admin/channels/{id}/test", protect("channels-write", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
			id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if err != nil || id <= 0 {
				s.fail(w, r, billing.ErrInput)
				return
			}
			var in modelhub.FetchOptions
			if !s.decodeOptional(w, r, &in) {
				return
			}
			result, err := modelhub.TestChannel(r.Context(), s.db, id, in)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			reply(w, http.StatusOK, result)
		}))
		mux.HandleFunc("POST /v1/admin/channels/{id}/test-model", protect("channels-write", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
			id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if err != nil || id <= 0 {
				s.fail(w, r, billing.ErrInput)
				return
			}
			var in struct {
				SpecID int64 `json:"spec_id,string"`
			}
			if !s.decode(w, r, &in) {
				return
			}
			if in.SpecID <= 0 {
				s.fail(w, r, billing.ErrInput)
				return
			}
			result, err := modelhub.TestModel(r.Context(), s.db, id, in.SpecID)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			reply(w, http.StatusOK, result)
		}))
	}
	if platform {
		mux.HandleFunc("GET /v1/admin/pricing", protect("pricing", func(w http.ResponseWriter, r *http.Request, _ int64, _ adminActor) {
			page, err := modelhub.ListModelPrices(r.Context(), s.db)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			reply(w, http.StatusOK, page)
		}))
		mux.HandleFunc("PUT /v1/admin/pricing/{id}", protect("pricing-write", func(w http.ResponseWriter, r *http.Request, _ int64, actor adminActor) {
			id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if err != nil || id <= 0 {
				s.fail(w, r, billing.ErrInput)
				return
			}
			var in modelhub.ModelPriceInput
			if !s.decode(w, r, &in) {
				return
			}
			item, err := modelhub.UpdateModelPrice(r.Context(), s.db, id, in)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			s.log.Info("model_price_updated", "admin_id", actor.ID, "model_price_id", id, "model", item.PublicModel)
			reply(w, http.StatusOK, item)
		}))
	}
	mux.HandleFunc("GET /v1/admin/image-prices", protect("image-prices", func(w http.ResponseWriter, r *http.Request, scopeID int64, _ adminActor) {
		prices, err := billing.AdminImagePrices(r.Context(), s.db, scopeID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		reply(w, 200, prices)
	}))
	if !platform {
		mux.HandleFunc("GET /v1/admin/image-settings", protect("image-settings", func(w http.ResponseWriter, r *http.Request, scopeID int64, _ adminActor) {
			settings, err := app.Settings(r.Context(), s.db, scopeID)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			reply(w, 200, settings)
		}))
		mux.HandleFunc("PUT /v1/admin/image-settings/application", protect("image-settings-write", func(w http.ResponseWriter, r *http.Request, scopeID int64, actor adminActor) {
			var body struct {
				Enabled *bool `json:"enabled"`
			}
			if !s.decode(w, r, &body) {
				return
			}
			if body.Enabled == nil {
				s.fail(w, r, billing.ErrInput)
				return
			}
			if err := app.SetTenantEnabled(r.Context(), s.db, scopeID, *body.Enabled); err != nil {
				s.fail(w, r, err)
				return
			}
			s.log.Info("tenant_image_app_updated", "tenant_id", scopeID, "admin_id", actor.ID, "enabled", *body.Enabled)
			w.WriteHeader(http.StatusNoContent)
		}))
		mux.HandleFunc("PUT /v1/admin/image-settings/default-membership", protect("image-settings-write", func(w http.ResponseWriter, r *http.Request, scopeID int64, actor adminActor) {
			var body struct {
				Enabled *bool `json:"enabled"`
			}
			if !s.decode(w, r, &body) {
				return
			}
			if body.Enabled == nil {
				s.fail(w, r, billing.ErrInput)
				return
			}
			if err := app.SetDefaultMembershipEnabled(r.Context(), s.db, scopeID, *body.Enabled); err != nil {
				s.fail(w, r, err)
				return
			}
			s.log.Info("default_membership_image_updated", "tenant_id", scopeID, "admin_id", actor.ID, "enabled", *body.Enabled)
			w.WriteHeader(http.StatusNoContent)
		}))
	}
	mux.HandleFunc("GET /v1/admin/refund-contact", protect("refund-contact", func(w http.ResponseWriter, r *http.Request, scopeID int64, _ adminActor) {
		card, err := billing.OwnRefundContact(r.Context(), s.db, scopeID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		reply(w, 200, card)
	}))
	mux.HandleFunc("PUT /v1/admin/refund-contact", protect("refund-contact-write", func(w http.ResponseWriter, r *http.Request, scopeID int64, actor adminActor) {
		var card billing.Contact
		if !s.decode(w, r, &card) {
			return
		}
		if err := billing.SetRefundContact(r.Context(), s.db, scopeID, card); err != nil {
			s.fail(w, r, err)
			return
		}
		s.log.Info("refund_contact_updated", "scope_id", scopeID, "admin_id", actor.ID)
		w.WriteHeader(204)
	}))
	mux.HandleFunc("PUT /v1/admin/image-prices/{spec}", protect("image-prices-write", func(w http.ResponseWriter, r *http.Request, scopeID int64, actor adminActor) {
		spec, err := strconv.ParseInt(r.PathValue("spec"), 10, 64)
		if err != nil || spec <= 0 {
			s.fail(w, r, billing.ErrInput)
			return
		}
		var settings billing.PriceSettings
		if !s.decode(w, r, &settings) {
			return
		}
		if err = billing.SetImagePrice(r.Context(), s.db, scopeID, spec, settings); err != nil {
			s.fail(w, r, err)
			return
		}
		s.log.Info("image_price_updated", "scope_id", scopeID, "admin_id", actor.ID, "spec_id", spec)
		w.WriteHeader(204)
	}))
}

type auditResponseWriter struct {
	http.ResponseWriter
	status int
}

func (w *auditResponseWriter) WriteHeader(status int) {
	if w.status != 0 && w.status != http.StatusOK {
		return
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *auditResponseWriter) Write(value []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(value)
}

func clientInfo(r *http.Request) identity.ClientInfo {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	return identity.ClientInfo{IP: ip, UserAgent: r.UserAgent()}
}

func (s *server) recordAdminLogin(r *http.Request, scope system.Scope, principalType string, principalID int64, account string, success bool, message string) {
	client := clientInfo(r)
	if err := system.RecordLogin(r.Context(), s.db, scope, principalType, principalID, account, client.IP, client.UserAgent, success, message); err != nil {
		s.log.Error("system_login_log_failed", "error", err, "scope", system.ScopeLabel(scope))
	}
}

func (s *server) recordOperation(r *http.Request, scope system.Scope, principalType string, actor adminActor, feature string, status int, duration time.Duration) {
	if err := system.RecordOperation(r.Context(), s.db, scope, principalType, actor.ID, actor.Account, feature, r.Method, r.Method, r.URL.Path, r.Header.Get("X-Request-ID"), status, duration, status < 400, ""); err != nil {
		s.log.Error("system_operation_log_failed", "error", err, "scope", system.ScopeLabel(scope))
	}
}

func (s *server) decode(w http.ResponseWriter, r *http.Request, dest any) bool {
	return s.decodeLimit(w, r, dest, 8192)
}

func (s *server) decodeLarge(w http.ResponseWriter, r *http.Request, dest any) bool {
	return s.decodeLimit(w, r, dest, 1<<20)
}

// decodeOptional accepts an empty body (saved channel values are used).
func (s *server) decodeOptional(w http.ResponseWriter, r *http.Request, dest any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	if err != nil {
		s.fail(w, r, billing.ErrInput)
		return false
	}
	if len(body) == 0 {
		return true
	}
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.DisallowUnknownFields()
	if dec.Decode(dest) != nil {
		s.fail(w, r, billing.ErrInput)
		return false
	}
	return true
}

func (s *server) decodeLimit(w http.ResponseWriter, r *http.Request, dest any, limit int64) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	if dec.Decode(dest) != nil || dec.Decode(&struct{}{}) != io.EOF {
		s.fail(w, r, billing.ErrInput)
		return false
	}
	return true
}

func (s *server) imagePrices(w http.ResponseWriter, r *http.Request) {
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
	for _, code := range apps {
		if code == "image" {
			prices, err := billing.ImagePrices(r.Context(), s.db, user.TenantID)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			reply(w, 200, prices)
			return
		}
	}
	reply(w, 403, map[string]string{"error": "image_access_required"})
}

// filterMenuItems drops leaf pages rejected by keep and any group left empty.
func filterMenuItems(items []system.MenuItem, keep func(string) bool) []system.MenuItem {
	result := make([]system.MenuItem, 0, len(items))
	for _, item := range items {
		if len(item.Children) > 0 {
			item.Children = filterMenuItems(item.Children, keep)
			if len(item.Children) == 0 {
				continue
			}
		} else if !keep(item.Key) {
			continue
		}
		result = append(result, item)
	}
	return result
}

type menuResponse struct {
	Key      string         `json:"key"`
	Label    string         `json:"label"`
	Children []menuResponse `json:"children,omitempty"`
}

func menuTree(items []system.MenuItem) []menuResponse {
	result := make([]menuResponse, 0, len(items))
	for _, item := range items {
		entry := menuResponse{Key: item.Key, Label: item.Label}
		if len(item.Children) > 0 {
			entry.Children = menuTree(item.Children)
		}
		result = append(result, entry)
	}
	return result
}

func isImagePermission(key string) bool {
	return key == "image-prices" || key == "image-prices-write" || key == "image-settings" || key == "image-settings-write"
}
