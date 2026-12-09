package alerting

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestParseCPUStatAndPercent(t *testing.T) {
	first, ok := parseCPUStat("cpu  100 0 100 800 0 0 0 0 0 0\ncpu0 1 2 3 4\n")
	if !ok || first.total != 1000 || first.idle != 800 {
		t.Fatalf("first = %+v ok=%v", first, ok)
	}
	second, ok := parseCPUStat("cpu  150 0 150 900 0 0 0 0 0 0\n")
	if !ok {
		t.Fatal("second parse failed")
	}
	pct, ok := cpuPercentBetween(first, second)
	if !ok || pct != 50 {
		t.Fatalf("pct = %v ok=%v, want 50", pct, ok)
	}
	if _, ok := parseCPUStat("intr 1 2 3\n"); ok {
		t.Fatal("missing cpu line must not parse")
	}
}

func TestParseMemInfoAndLoadAvg(t *testing.T) {
	total, available := parseMemInfo("MemTotal:       16384000 kB\nMemFree: 100 kB\nMemAvailable:    8192000 kB\n")
	if total != 16384000*1024 || available != 8192000*1024 {
		t.Fatalf("total=%d available=%d", total, available)
	}
	load1, load5, load15 := parseLoadAvg("0.50 1.25 2.00 1/234 5678\n")
	if load1 == nil || *load1 != 0.5 || load5 == nil || *load5 != 1.25 || load15 == nil || *load15 != 2 {
		t.Fatalf("loads = %v %v %v", load1, load5, load15)
	}
}

func TestFillTrendAlways24Buckets(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 34, 0, 0, time.UTC)
	points := []TrendPoint{{Hour: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC), Created: 3, Succeeded: 2, Failed: 1}}
	trend := fillTrend(points, now)
	if len(trend) != 24 {
		t.Fatalf("len = %d, want 24", len(trend))
	}
	if !trend[0].Hour.Equal(time.Date(2026, 12, 8, 13, 0, 0, 0, time.UTC)) {
		t.Fatalf("first hour = %v", trend[0].Hour)
	}
	if trend[23].Created != 3 || trend[22].Created != 0 {
		t.Fatalf("last buckets = %+v %+v", trend[22], trend[23])
	}
}

func TestWorkerHealthInference(t *testing.T) {
	age := int64(900)
	if got := workerHealth(TaskBacklog{RunningLeases: 2, DuePending: 5}); got.Status != StatusOK {
		t.Fatalf("running leases: %+v", got)
	}
	if got := workerHealth(TaskBacklog{}); got.Status != StatusOK {
		t.Fatalf("idle: %+v", got)
	}
	if got := workerHealth(TaskBacklog{DuePending: 3, OldestDueAgeS: &age}); got.Status != StatusDown {
		t.Fatalf("stale backlog: %+v", got)
	}
	young := int64(30)
	if got := workerHealth(TaskBacklog{DuePending: 1, OldestDueAgeS: &young}); got.Status != StatusWarn {
		t.Fatalf("young backlog: %+v", got)
	}
}

func TestSnapshotDegradesWhenDependenciesDown(t *testing.T) {
	svc := &Service{
		PingMySQL: func(context.Context) error { return errors.New("connection refused") },
		PingRedis: func(context.Context) error { return nil },
		Host:      func() HostStats { return HostStats{CPUCores: 4} },
	}
	snap := svc.Snapshot(context.Background(), Options{})
	status := map[string]string{}
	for _, svcHealth := range snap.Services {
		status[svcHealth.Name] = svcHealth.Status
	}
	if status["api"] != StatusOK || status["mysql"] != StatusDown ||
		status["redis"] != StatusOK || status["worker"] != StatusUnknown {
		t.Fatalf("statuses = %v", status)
	}
	if snap.Threshold.FailureRateThreshold != 0.2 || snap.Threshold.MinSamples != 10 {
		t.Fatalf("defaults not applied: %+v", snap.Threshold)
	}
	found := false
	for _, alert := range snap.Alerts {
		if alert.Code == "mysql_down" && alert.Level == "critical" {
			found = true
		}
	}
	if !found {
		t.Fatalf("alerts = %+v", snap.Alerts)
	}
	if len(snap.Tasks.Trend24H) != 24 || snap.Channels == nil {
		t.Fatalf("empty sections must still render: %+v", snap.Tasks)
	}
}

func TestDeriveAlertsThresholds(t *testing.T) {
	hot := 96.0
	snap := Snapshot{
		Host:      HostStats{DiskPercent: &hot},
		Tasks:     TaskBacklog{Dead: 2, Unknown: 1},
		Threshold: Options{FailureRateThreshold: 0.2, MinSamples: 10},
		Channels: []ChannelRate{
			{Code: "a", Name: "A", Finished24H: 100, Failed24H: 30, FailureRate: 0.3, Alert: true},
			{Code: "b", Name: "B", Finished24H: 5, Failed24H: 5, FailureRate: 1, Alert: false},
		},
	}
	codes := map[string]string{}
	for _, alert := range deriveAlerts(snap) {
		codes[alert.Code] = alert.Level
	}
	if codes["disk_high"] != "critical" || codes["tasks_dead"] != "warn" ||
		codes["tasks_unknown"] != "warn" || codes["channel_failure_rate"] != "warn" {
		t.Fatalf("codes = %v", codes)
	}
}
