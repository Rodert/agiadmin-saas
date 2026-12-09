package modelhub

// Multi-channel scheduling, internal to the model hub. The same public
// model may be served by several channels; priority, weight, health and
// failure cooldown live here and are not visible to tenants, payment, tasks
// or the points ledger.
//
// Retry contract: a request the upstream definitely did not accept may be
// retried on another route (exclude the tried spec); a request that may
// have been accepted (unknown) must never be resubmitted to another
// channel. Charging stays with the caller and happens once, on success.

import (
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"time"

	"gorm.io/gorm"
)

var ErrNoRoute = errors.New("no available route for model")

// Route is one usable channel+spec for a public model.
type Route struct {
	SpecID          int64
	ChannelID       int64
	AppCode         string
	PublicModel     string
	UpstreamModel   string
	SpecCode        string
	ProviderType    string
	Endpoint        string
	SecretRef       string
	ModelPriceID    int64
	DefaultSupply   string
	DefaultRetail   string
	MaxQuantity     int
	PriceJSON       string
	SupplyPriceJSON string
	BillingMode     string
	// Supply/Retail are resolved points (price_rule overrides applied) for
	// image routes; empty for chat routes priced by PriceChat.
	Supply         string
	Retail         string
	Priority       int
	Weight         int
	HealthStatus   string
	CooldownUntil  *time.Time
	ConsecutiveErr int `gorm:"column:consecutive_failures"`
}

// Query selects routes for one public model. ProviderType optionally pins
// the upstream protocol (e.g. Claude models only via claude channels).
type Query struct {
	AppCode        string
	PublicModel    string
	ProviderType   string
	ExcludeSpecIDs []int64
}

// router picks routes and records health. DB may be a transaction.
type router struct {
	DB               *gorm.DB
	FailureThreshold int           // consecutive failures before cooldown (default 3)
	CooldownBase     time.Duration // first cooldown (default 30s, doubling)
	CooldownMax      time.Duration // cooldown cap (default 10m)
	Now              func() time.Time
	RandInt          func(n int) int // weighted pick source, injectable for tests
}

func newRouter(db *gorm.DB) *router {
	return &router{DB: db}
}

// PickRoute selects one usable route for a public model. This and
// ReportRouteSuccess/ReportRouteFailure are the scheduling surface exposed
// to the rest of the backend.
func PickRoute(ctx context.Context, db *gorm.DB, q Query) (Route, error) {
	return newRouter(db).pick(ctx, q)
}

func ReportRouteSuccess(ctx context.Context, db *gorm.DB, specID int64) error {
	return newRouter(db).reportSuccess(ctx, specID)
}

func ReportRouteFailure(ctx context.Context, db *gorm.DB, specID int64) error {
	return newRouter(db).reportFailure(ctx, specID)
}

func (s *router) threshold() int {
	if s.FailureThreshold > 0 {
		return s.FailureThreshold
	}
	return 3
}
func (s *router) cooldownBase() time.Duration {
	if s.CooldownBase > 0 {
		return s.CooldownBase
	}
	return 30 * time.Second
}
func (s *router) cooldownMax() time.Duration {
	if s.CooldownMax > 0 {
		return s.CooldownMax
	}
	return 10 * time.Minute
}
func (s *router) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now().UTC()
}
func (s *router) randInt(n int) int {
	if s.RandInt != nil {
		return s.RandInt(n)
	}
	return rand.IntN(n)
}

// candidates lists every active route for the model, best priority first.
func (s *router) candidates(ctx context.Context, q Query) ([]Route, error) {
	query := s.DB.WithContext(ctx).Table("channel_spec s").
		Select(`s.id AS spec_id,s.channel_id,s.app_code,s.public_model,s.upstream_model,s.spec_code,
		 c.provider_type,c.endpoint,c.secret_ref,COALESCE(p.id,0) AS model_price_id,
		 COALESCE(p.default_supply,0) AS default_supply,COALESCE(p.default_retail,0) AS default_retail,
		 COALESCE(p.max_quantity,1) AS max_quantity,COALESCE(p.price_json,'{}') AS price_json,
		 COALESCE(p.supply_price_json,'{}') AS supply_price_json,
		 COALESCE(p.billing_mode,IF(s.app_code='image','per_image','usage')) AS billing_mode,
		 s.priority,s.weight,s.health_status,s.cooldown_until,s.consecutive_failures`).
		Joins("JOIN channel c ON c.id=s.channel_id").
		Joins("LEFT JOIN model_price p ON p.app_code=s.app_code AND p.public_model=s.public_model").
		Where("s.app_code=? AND s.public_model=? AND s.status='active' AND c.status='active'", q.AppCode, q.PublicModel)
	if q.ProviderType != "" {
		query = query.Where("c.provider_type=?", q.ProviderType)
	}
	routes := []Route{}
	err := query.Order("s.priority ASC,s.weight DESC,s.id ASC").Scan(&routes).Error
	return routes, err
}

// pick returns one usable route: lowest priority tier first, weighted within
// the tier, skipping excluded and cooling-down routes. When every route is
// cooling down the one whose cooldown expires first is returned as a probe,
// so a model never hard-fails only because of health state.
func (s *router) pick(ctx context.Context, q Query) (Route, error) {
	candidates, err := s.candidates(ctx, q)
	if err != nil {
		return Route{}, err
	}
	return selectRoute(candidates, q.ExcludeSpecIDs, s.now(), s.randInt)
}

// selectRoute is the pure selection rule behind Pick.
func selectRoute(candidates []Route, exclude []int64, now time.Time, randInt func(n int) int) (Route, error) {
	available := make([]Route, 0, len(candidates))
	var cooling []Route
	for _, route := range candidates {
		if slices.Contains(exclude, route.SpecID) {
			continue
		}
		if route.CooldownUntil != nil && route.CooldownUntil.After(now) {
			cooling = append(cooling, route)
			continue
		}
		available = append(available, route)
	}
	if len(available) == 0 {
		if len(cooling) == 0 {
			return Route{}, ErrNoRoute
		}
		slices.SortFunc(cooling, func(a, b Route) int {
			if !a.CooldownUntil.Equal(*b.CooldownUntil) {
				if a.CooldownUntil.Before(*b.CooldownUntil) {
					return -1
				}
				return 1
			}
			return a.Priority - b.Priority
		})
		return cooling[0], nil
	}
	best := available[0].Priority
	tier := available[:0:0]
	totalWeight := 0
	for _, route := range available {
		if route.Priority < best {
			best = route.Priority
		}
	}
	for _, route := range available {
		if route.Priority == best {
			tier = append(tier, route)
			weight := route.Weight
			if weight <= 0 {
				weight = 1
			}
			totalWeight += weight
		}
	}
	if len(tier) == 1 || totalWeight <= 0 {
		return tier[0], nil
	}
	pick := 0
	if randInt != nil {
		pick = randInt(totalWeight)
	}
	for _, route := range tier {
		weight := route.Weight
		if weight <= 0 {
			weight = 1
		}
		if pick < weight {
			return route, nil
		}
		pick -= weight
	}
	return tier[len(tier)-1], nil
}

// cooldownFor is the cooldown after failures consecutive failures: none
// below the threshold, then base doubling per extra failure, capped.
func (s *router) cooldownFor(failures int) time.Duration {
	if failures < s.threshold() {
		return 0
	}
	cooldown := s.cooldownBase()
	for i := s.threshold(); i < failures; i++ {
		cooldown *= 2
		if cooldown >= s.cooldownMax() {
			return s.cooldownMax()
		}
	}
	if cooldown > s.cooldownMax() {
		return s.cooldownMax()
	}
	return cooldown
}

// reportSuccess marks a route healthy again.
func (s *router) reportSuccess(ctx context.Context, specID int64) error {
	if specID <= 0 {
		return nil
	}
	return s.DB.WithContext(ctx).Exec(`UPDATE channel_spec
	 SET consecutive_failures=0,cooldown_until=NULL,health_status='healthy',last_success_at=?
	 WHERE id=?`, s.now(), specID).Error
}

// reportFailure records one upstream failure and starts/extends cooldown
// once the consecutive-failure threshold is reached.
func (s *router) reportFailure(ctx context.Context, specID int64) error {
	if specID <= 0 {
		return nil
	}
	var failures int
	if err := s.DB.WithContext(ctx).Table("channel_spec").Select("consecutive_failures").
		Where("id=?", specID).Take(&failures).Error; err != nil {
		return err
	}
	failures++
	cooldown := s.cooldownFor(failures)
	health := "unhealthy"
	var until any
	if cooldown > 0 {
		health = "cooldown"
		until = s.now().Add(cooldown)
	}
	return s.DB.WithContext(ctx).Exec(`UPDATE channel_spec
	 SET consecutive_failures=?,cooldown_until=?,health_status=?,last_failure_at=?
	 WHERE id=?`, failures, until, health, s.now(), specID).Error
}
