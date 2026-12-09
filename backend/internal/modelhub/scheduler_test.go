package modelhub

import (
	"errors"
	"testing"
	"time"
)

func route(id int64, priority, weight int) Route {
	return Route{SpecID: id, Priority: priority, Weight: weight, HealthStatus: "healthy"}
}

func TestSelectRoutePrefersLowestPriorityTier(t *testing.T) {
	now := time.Now()
	candidates := []Route{route(1, 200, 100), route(2, 100, 1), route(3, 300, 100)}
	got, err := selectRoute(candidates, nil, now, func(int) int { return 0 })
	if err != nil || got.SpecID != 2 {
		t.Fatalf("selectRoute = %+v, %v; want spec 2", got, err)
	}
}

func TestSelectRouteWeightedWithinTier(t *testing.T) {
	now := time.Now()
	candidates := []Route{route(1, 100, 1), route(2, 100, 3)}
	// Weight ranges: spec1 [0,1), spec2 [1,4).
	for pick, want := range map[int]int64{0: 1, 1: 2, 3: 2} {
		got, err := selectRoute(candidates, nil, now, func(int) int { return pick })
		if err != nil || got.SpecID != want {
			t.Fatalf("pick %d: selectRoute = %+v, %v; want spec %d", pick, got, err, want)
		}
	}
}

func TestSelectRouteSkipsCoolingDownAndExcluded(t *testing.T) {
	now := time.Now()
	cooling := route(1, 10, 1)
	until := now.Add(time.Minute)
	cooling.CooldownUntil = &until
	candidates := []Route{cooling, route(2, 100, 1), route(3, 100, 1)}
	got, err := selectRoute(candidates, []int64{2}, now, func(int) int { return 0 })
	if err != nil || got.SpecID != 3 {
		t.Fatalf("selectRoute = %+v, %v; want spec 3 (1 cooling, 2 excluded)", got, err)
	}
	// Expired cooldown is usable again.
	expired := now.Add(-time.Second)
	cooling.CooldownUntil = &expired
	got, err = selectRoute([]Route{cooling, route(2, 100, 1)}, nil, now, func(int) int { return 0 })
	if err != nil || got.SpecID != 1 {
		t.Fatalf("selectRoute = %+v, %v; want spec 1 after cooldown expiry", got, err)
	}
}

func TestSelectRouteAllCoolingProbesEarliestExpiry(t *testing.T) {
	now := time.Now()
	a, b := route(1, 10, 1), route(2, 100, 1)
	untilA, untilB := now.Add(5*time.Minute), now.Add(time.Minute)
	a.CooldownUntil, b.CooldownUntil = &untilA, &untilB
	got, err := selectRoute([]Route{a, b}, nil, now, func(int) int { return 0 })
	if err != nil || got.SpecID != 2 {
		t.Fatalf("selectRoute = %+v, %v; want earliest-expiring spec 2", got, err)
	}
	if _, err := selectRoute([]Route{a, b}, []int64{1, 2}, now, nil); !errors.Is(err, ErrNoRoute) {
		t.Fatalf("Select all excluded err = %v; want ErrNoRoute", err)
	}
}

func TestSelectRouteFailoverExcludesTriedRoute(t *testing.T) {
	now := time.Now()
	candidates := []Route{route(1, 100, 1), route(2, 100, 1), route(3, 200, 1)}
	first, err := selectRoute(candidates, nil, now, func(int) int { return 0 })
	if err != nil {
		t.Fatal(err)
	}
	second, err := selectRoute(candidates, []int64{first.SpecID}, now, func(int) int { return 0 })
	if err != nil || second.SpecID == first.SpecID {
		t.Fatalf("failover = %+v, %v; want a different route than %d", second, err, first.SpecID)
	}
	third, err := selectRoute(candidates, []int64{first.SpecID, second.SpecID}, now, func(int) int { return 0 })
	if err != nil || third.SpecID != 3 {
		t.Fatalf("second failover = %+v, %v; want spec 3", third, err)
	}
}

func TestCooldownForThresholdAndBackoff(t *testing.T) {
	s := &router{FailureThreshold: 3, CooldownBase: 30 * time.Second, CooldownMax: 10 * time.Minute}
	cases := map[int]time.Duration{
		0: 0, 2: 0, 3: 30 * time.Second, 4: time.Minute, 5: 2 * time.Minute,
		8: 10 * time.Minute, 30: 10 * time.Minute,
	}
	for failures, want := range cases {
		if got := s.cooldownFor(failures); got != want {
			t.Errorf("cooldownFor(%d) = %v; want %v", failures, got, want)
		}
	}
}
