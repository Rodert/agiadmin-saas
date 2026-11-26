package httpapi

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strconv"

	"agiadmin/backend/internal/app"
	"agiadmin/backend/internal/billing"
	"agiadmin/backend/internal/identity"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// Platform operations run on the platform root. Tenant operations use the
// verified tenant route, including the /t/{id}/ form.
func (s *server) operations(mux *http.ServeMux, platform bool) {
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
	}
	mux.HandleFunc("GET /v1/admin/entry", func(w http.ResponseWriter, r *http.Request) {
		name := "平台后台"
		if !platform {
			name = site(r).Name
		}
		reply(w, 200, map[string]string{"scope": area, "name": name})
	})

	protect := func(feature string, handler adminHandler) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			scopeID := scope(r)
			if !s.checkAttempts(w, r, scopeID, "admin", "check") {
				return
			}
			deny := func() {
				if s.allowAttempts(w, r, scopeID, "admin") {
					s.fail(w, r, identity.ErrInvalid)
				}
			}
			account, password, ok := r.BasicAuth()
			if !ok {
				deny()
				return
			}
			query := s.db.WithContext(r.Context()).Table("platform_admin")
			if !platform {
				query = s.db.WithContext(r.Context()).Table("tenant_admin").Where("tenant_id=?", scopeID)
			}
			var actor adminActor
			err := query.Where("account=? AND role IN ('owner','viewer') AND status='active'", account).Take(&actor).Error
			if err == gorm.ErrRecordNotFound {
				deny()
				return
			}
			if err != nil {
				s.fail(w, r, err)
				return
			}
			if bcrypt.CompareHashAndPassword([]byte(actor.PasswordHash), []byte(password)) != nil {
				deny()
				return
			}
			if actor.Role == "viewer" && feature != "menu" && feature != "overview" && feature != "security" {
				reply(w, 403, map[string]string{"error": "forbidden"})
				return
			}
			media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if r.Method != http.MethodGet && media != "application/json" {
				reply(w, 415, map[string]string{"error": "json_required"})
				return
			}
			if feature == "image-prices" {
				allowed, err := app.ImageEnabled(r.Context(), s.db, scopeID)
				if err != nil {
					s.fail(w, r, err)
					return
				}
				if !allowed {
					reply(w, 403, map[string]string{"error": "image_access_required"})
					return
				}
			}
			handler(w, r, scopeID, actor)
		}
	}
	s.management(mux, platform, protect)
	mux.HandleFunc("GET /v1/admin/"+area+"/menu", protect("menu", func(w http.ResponseWriter, r *http.Request, scopeID int64, actor adminActor) {
		items := []menuItem{{"overview", "工作台"}}
		if actor.Role == "owner" {
			if platform {
				items = append(items, menuItem{"tenants", "租户管理"})
			} else {
				items = append(items, menuItem{"users", "用户管理"}, menuItem{"site-settings", "站点设置"})
			}
			items = append(items, menuItem{"admins", "管理员管理"})
			enabled, err := app.ImageEnabled(r.Context(), s.db, scopeID)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			if enabled {
				items = append(items, menuItem{"image-prices", "模型定价"})
			}
			items = append(items, menuItem{"refund-contact", "退款联系方式"})
		}
		items = append(items, menuItem{"security", "账号安全"})
		reply(w, 200, map[string]any{"scope": area, "role": actor.Role, "items": items})
	}))
	mux.HandleFunc("GET /v1/admin/image-prices", protect("image-prices", func(w http.ResponseWriter, r *http.Request, scopeID int64, _ adminActor) {
		prices, err := billing.AdminImagePrices(r.Context(), s.db, scopeID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		reply(w, 200, prices)
	}))
	mux.HandleFunc("PUT /v1/admin/refund-contact", protect("refund-contact", func(w http.ResponseWriter, r *http.Request, scopeID int64, actor adminActor) {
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
	mux.HandleFunc("PUT /v1/admin/image-prices/{spec}", protect("image-prices", func(w http.ResponseWriter, r *http.Request, scopeID int64, actor adminActor) {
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
	path := "POST /v1/admin/refund-records"
	if platform {
		path = "POST /v1/admin/tenants/{tenant}/refund-records"
	}
	mux.HandleFunc(path, protect("refund-records", func(w http.ResponseWriter, r *http.Request, scopeID int64, actor adminActor) {
		actorType := "tenant_admin"
		if platform {
			id, err := strconv.ParseInt(r.PathValue("tenant"), 10, 64)
			if err != nil || id <= 0 {
				s.fail(w, r, billing.ErrInput)
				return
			}
			scopeID = id
			actorType = "platform_admin"
		}
		var in billing.ManualRefund
		if !s.decode(w, r, &in) {
			return
		}
		result, err := billing.RecordRefund(r.Context(), s.db, scopeID, actor.ID, actorType, in)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		s.log.Info("manual_refund_recorded", "tenant_id", scopeID, "operator_type", actorType, "operator_id", actor.ID, "refund_no", result.RefundNo, "account_action", result.AccountAction)
		reply(w, 200, result)
	}))
}

func (s *server) decode(w http.ResponseWriter, r *http.Request, dest any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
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
