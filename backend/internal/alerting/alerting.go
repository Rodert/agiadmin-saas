// Package alerting builds the platform operations snapshot: service
// health (API / Worker / MySQL / Redis), host CPU/memory/disk, task
// backlog by status with a 24h trend, and per-channel failure rates
// with threshold alerts.
//
// It is read-only and low-coupled: it queries the shared tables
// (ai_task, ai_task_job, consumption_log, channel, channel_spec) and
// receives MySQL/Redis pingers from the caller, so it imports no other
// internal package. There is no worker heartbeat table; worker health
// is inferred from job leases and due backlog (see workerHealth).
package alerting

import (
	"context"
	"fmt"
	"runtime"
	"sort"
	"time"

	"gorm.io/gorm"
)

var startedAt = time.Now()

// Service status values.
const (
	StatusOK      = "ok"
	StatusWarn    = "warn"
	StatusDown    = "down"
	StatusUnknown = "unknown"
)

// Options tunes the channel failure-rate alert.
type Options struct {
	// FailureRateThreshold is the 24h failure rate (0..1) at or above
	// which a channel alerts. Default 0.2.
	FailureRateThreshold float64
	// MinSamples is the minimum finished calls in 24h before the rate
	// is judged, so one failed call does not page anyone. Default 10.
	MinSamples int64
}

func (o Options) withDefaults() Options {
	if o.FailureRateThreshold <= 0 || o.FailureRateThreshold > 1 {
		o.FailureRateThreshold = 0.2
	}
	if o.MinSamples <= 0 {
		o.MinSamples = 10
	}
	return o
}

type ServiceHealth struct {
	Name      string `json:"name"`
	Status    string `json:"status"`
	Detail    string `json:"detail"`
	LatencyMS int64  `json:"latency_ms,omitempty"`
}

type HostStats struct {
	CPUPercent    *float64 `json:"cpu_percent"`
	CPUCores      int      `json:"cpu_cores"`
	Load1         *float64 `json:"load1"`
	Load5         *float64 `json:"load5"`
	Load15        *float64 `json:"load15"`
	MemTotalBytes uint64   `json:"mem_total_bytes"`
	MemUsedBytes  uint64   `json:"mem_used_bytes"`
	MemPercent    *float64 `json:"mem_percent"`
	DiskPath      string   `json:"disk_path"`
	DiskTotalByte uint64   `json:"disk_total_bytes"`
	DiskUsedBytes uint64   `json:"disk_used_bytes"`
	DiskPercent   *float64 `json:"disk_percent"`
	Goroutines    int      `json:"goroutines"`
	UptimeSeconds int64    `json:"uptime_seconds"`
}

type StatusCount struct {
	Status string `json:"status"`
	Count  int64  `json:"count"`
}

type TrendPoint struct {
	Hour      time.Time `json:"hour"`
	Created   int64     `json:"created"`
	Succeeded int64     `json:"succeeded"`
	Failed    int64     `json:"failed"`
}

type TaskBacklog struct {
	ByStatus         []StatusCount `json:"by_status"`
	Backlog          int64         `json:"backlog"` // queued + running + retry_wait
	Dead             int64         `json:"dead"`
	Unknown          int64         `json:"unknown"`
	OldestQueuedAgeS *int64        `json:"oldest_queued_age_seconds"`
	Trend24H         []TrendPoint  `json:"trend_24h"`
	RunningLeases    int64         `json:"running_leases"`
	DuePending       int64         `json:"due_pending"`
	OldestDueAgeS    *int64        `json:"oldest_due_age_seconds"`
	ExpiredLeases    int64         `json:"expired_leases"`
}

type ChannelRate struct {
	ChannelID           int64   `json:"channel_id"`
	Code                string  `json:"code"`
	Name                string  `json:"name"`
	Status              string  `json:"status"`
	Finished24H         int64   `json:"finished_24h"`
	Failed24H           int64   `json:"failed_24h"`
	FailureRate         float64 `json:"failure_rate"`
	Alert               bool    `json:"alert"`
	UnhealthySpecs      int64   `json:"unhealthy_specs"`
	MaxConsecutiveFails int64   `json:"max_consecutive_failures"`
}

type Alert struct {
	Level   string `json:"level"` // warn | critical
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Snapshot struct {
	GeneratedAt time.Time       `json:"generated_at"`
	Services    []ServiceHealth `json:"services"`
	Host        HostStats       `json:"host"`
	Tasks       TaskBacklog     `json:"tasks"`
	Channels    []ChannelRate   `json:"channels"`
	Threshold   Options         `json:"threshold"`
	Alerts      []Alert         `json:"alerts"`
}

// Service is the alerting read model. Pingers may be nil (reported as
// unknown). Host may be nil (reads /proc and statfs).
type Service struct {
	DB        *gorm.DB
	PingMySQL func(ctx context.Context) error
	PingRedis func(ctx context.Context) error
	Host      func() HostStats
	Now       func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// Snapshot never fails wholesale: a dead MySQL/Redis is reported in
// Services/Alerts with the dependent sections empty, so the page still
// renders exactly when it is needed most.
func (s *Service) Snapshot(ctx context.Context, opts Options) Snapshot {
	opts = opts.withDefaults()
	snap := Snapshot{
		GeneratedAt: s.now(),
		Threshold:   opts,
		Channels:    []ChannelRate{},
		Alerts:      []Alert{},
	}
	snap.Tasks.ByStatus = []StatusCount{}
	snap.Tasks.Trend24H = fillTrend(nil, snap.GeneratedAt)

	host := readHost
	if s.Host != nil {
		host = s.Host
	}
	snap.Host = host()
	snap.Host.Goroutines = runtime.NumGoroutine()
	snap.Host.UptimeSeconds = int64(time.Since(startedAt).Seconds())

	api := ServiceHealth{Name: "api", Status: StatusOK,
		Detail: fmt.Sprintf("进程存活，goroutine %d，运行 %ds", snap.Host.Goroutines, snap.Host.UptimeSeconds)}
	mysql := pingHealth(ctx, "mysql", s.PingMySQL)
	redis := pingHealth(ctx, "redis", s.PingRedis)
	worker := ServiceHealth{Name: "worker", Status: StatusUnknown, Detail: "MySQL 不可用，无法推断 Worker 状态"}

	if mysql.Status == StatusOK && s.DB != nil {
		if err := s.loadTasks(ctx, &snap); err != nil {
			mysql.Status = StatusWarn
			mysql.Detail = "Ping 正常但任务查询失败：" + err.Error()
		} else {
			worker = workerHealth(snap.Tasks)
		}
		if err := s.loadChannels(ctx, &snap, opts); err != nil && mysql.Status == StatusOK {
			mysql.Status = StatusWarn
			mysql.Detail = "Ping 正常但渠道查询失败：" + err.Error()
		}
	}
	snap.Services = []ServiceHealth{api, worker, mysql, redis}
	snap.Alerts = deriveAlerts(snap)
	return snap
}

func pingHealth(ctx context.Context, name string, ping func(context.Context) error) ServiceHealth {
	if ping == nil {
		return ServiceHealth{Name: name, Status: StatusUnknown, Detail: "未配置探活"}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	start := time.Now()
	if err := ping(ctx); err != nil {
		return ServiceHealth{Name: name, Status: StatusDown, Detail: err.Error(),
			LatencyMS: time.Since(start).Milliseconds()}
	}
	return ServiceHealth{Name: name, Status: StatusOK, Detail: "Ping 正常",
		LatencyMS: time.Since(start).Milliseconds()}
}

// workerHealth infers worker liveness from ai_task_job: a live worker
// holds an unexpired lease while running a job. Due pending jobs with
// no running lease mean either an idle queue between polls (brief) or
// no worker consuming; the oldest due age separates the two.
func workerHealth(t TaskBacklog) ServiceHealth {
	switch {
	case t.RunningLeases > 0:
		return ServiceHealth{Name: "worker", Status: StatusOK,
			Detail: fmt.Sprintf("%d 个作业租约活跃，到期积压 %d", t.RunningLeases, t.DuePending)}
	case t.DuePending == 0:
		return ServiceHealth{Name: "worker", Status: StatusOK, Detail: "无到期积压（无活跃租约，可能空闲）"}
	case t.OldestDueAgeS != nil && *t.OldestDueAgeS >= 600:
		return ServiceHealth{Name: "worker", Status: StatusDown,
			Detail: fmt.Sprintf("到期积压 %d，最老已等待 %ds 且无活跃租约，疑似无 Worker 消费", t.DuePending, *t.OldestDueAgeS)}
	default:
		age := int64(0)
		if t.OldestDueAgeS != nil {
			age = *t.OldestDueAgeS
		}
		return ServiceHealth{Name: "worker", Status: StatusWarn,
			Detail: fmt.Sprintf("到期积压 %d，最老已等待 %ds 且无活跃租约", t.DuePending, age)}
	}
}

func (s *Service) loadTasks(ctx context.Context, snap *Snapshot) error {
	db := s.DB.WithContext(ctx)
	var rows []StatusCount
	if err := db.Raw(`SELECT status, COUNT(*) AS count FROM ai_task GROUP BY status`).Scan(&rows).Error; err != nil {
		return err
	}
	// Stable order: known lifecycle first, anything else after.
	order := map[string]int{"queued": 0, "running": 1, "retry_wait": 2, "success": 3,
		"partial_success": 4, "failed": 5, "dead": 6, "unknown": 7}
	sort.Slice(rows, func(i, j int) bool {
		oi, oki := order[rows[i].Status]
		oj, okj := order[rows[j].Status]
		if oki && okj {
			return oi < oj
		}
		if oki != okj {
			return oki
		}
		return rows[i].Status < rows[j].Status
	})
	if rows == nil {
		rows = []StatusCount{}
	}
	snap.Tasks.ByStatus = rows
	for _, row := range rows {
		switch row.Status {
		case "queued", "running", "retry_wait":
			snap.Tasks.Backlog += row.Count
		case "dead":
			snap.Tasks.Dead = row.Count
		case "unknown":
			snap.Tasks.Unknown = row.Count
		}
	}
	var queue struct {
		OldestQueuedAgeS *int64
		RunningLeases    int64
		DuePending       int64
		OldestDueAgeS    *int64
		ExpiredLeases    int64
	}
	if err := db.Raw(`
		SELECT
		  (SELECT TIMESTAMPDIFF(SECOND, MIN(created_at), UTC_TIMESTAMP(6)) FROM ai_task WHERE status='queued') AS oldest_queued_age_s,
		  (SELECT COUNT(*) FROM ai_task_job WHERE status='running' AND lease_until>UTC_TIMESTAMP(6)) AS running_leases,
		  (SELECT COUNT(*) FROM ai_task_job WHERE status='pending' AND next_run_at<=UTC_TIMESTAMP(6)) AS due_pending,
		  (SELECT TIMESTAMPDIFF(SECOND, MIN(next_run_at), UTC_TIMESTAMP(6)) FROM ai_task_job WHERE status='pending' AND next_run_at<=UTC_TIMESTAMP(6)) AS oldest_due_age_s,
		  (SELECT COUNT(*) FROM ai_task_job WHERE status='running' AND lease_until<=UTC_TIMESTAMP(6)) AS expired_leases`).
		Scan(&queue).Error; err != nil {
		return err
	}
	snap.Tasks.OldestQueuedAgeS = queue.OldestQueuedAgeS
	snap.Tasks.RunningLeases = queue.RunningLeases
	snap.Tasks.DuePending = queue.DuePending
	snap.Tasks.OldestDueAgeS = queue.OldestDueAgeS
	snap.Tasks.ExpiredLeases = queue.ExpiredLeases

	var trend []struct {
		Hour      string
		Created   int64
		Succeeded int64
		Failed    int64
	}
	if err := db.Raw(`
		SELECT DATE_FORMAT(created_at, '%Y-%m-%d %H:00:00') AS hour,
		  COUNT(*) AS created,
		  CAST(SUM(status IN ('success','partial_success')) AS SIGNED) AS succeeded,
		  CAST(SUM(status IN ('failed','dead','unknown')) AS SIGNED) AS failed
		FROM ai_task
		WHERE created_at >= DATE_SUB(UTC_TIMESTAMP(6), INTERVAL 24 HOUR)
		GROUP BY hour ORDER BY hour`).Scan(&trend).Error; err != nil {
		return err
	}
	points := make([]TrendPoint, 0, len(trend))
	for _, row := range trend {
		hour, err := time.ParseInLocation("2006-01-02 15:04:05", row.Hour, time.UTC)
		if err != nil {
			continue
		}
		points = append(points, TrendPoint{Hour: hour, Created: row.Created, Succeeded: row.Succeeded, Failed: row.Failed})
	}
	snap.Tasks.Trend24H = fillTrend(points, snap.GeneratedAt)
	return nil
}

// fillTrend returns exactly 24 hourly buckets ending at now's hour.
func fillTrend(points []TrendPoint, now time.Time) []TrendPoint {
	byHour := make(map[time.Time]TrendPoint, len(points))
	for _, p := range points {
		byHour[p.Hour.UTC().Truncate(time.Hour)] = p
	}
	end := now.UTC().Truncate(time.Hour)
	out := make([]TrendPoint, 0, 24)
	for i := 23; i >= 0; i-- {
		hour := end.Add(-time.Duration(i) * time.Hour)
		point := byHour[hour]
		point.Hour = hour
		out = append(out, point)
	}
	return out
}

func (s *Service) loadChannels(ctx context.Context, snap *Snapshot, opts Options) error {
	var rows []ChannelRate
	// Failure rate denominator is finished calls only (success/failed/
	// dead/unknown); queued/running calls have no outcome yet.
	err := s.DB.WithContext(ctx).Raw(`
		SELECT c.id AS channel_id, c.code, c.name, c.status,
		  CAST(COALESCE(SUM(cl.run_status IN ('success','failed','dead','unknown')),0) AS SIGNED) AS finished_24h,
		  CAST(COALESCE(SUM(cl.run_status IN ('failed','dead','unknown')),0) AS SIGNED) AS failed_24h,
		  (SELECT COUNT(*) FROM channel_spec sp WHERE sp.channel_id=c.id AND sp.health_status<>'healthy') AS unhealthy_specs,
		  COALESCE((SELECT MAX(sp.consecutive_failures) FROM channel_spec sp WHERE sp.channel_id=c.id),0) AS max_consecutive_fails
		FROM channel c
		LEFT JOIN consumption_log cl ON cl.channel_id=c.id
		  AND cl.created_at >= DATE_SUB(UTC_TIMESTAMP(6), INTERVAL 24 HOUR)
		GROUP BY c.id, c.code, c.name, c.status
		ORDER BY c.id`).Scan(&rows).Error
	if err != nil {
		return err
	}
	for i := range rows {
		if rows[i].Finished24H > 0 {
			rows[i].FailureRate = float64(rows[i].Failed24H) / float64(rows[i].Finished24H)
		}
		rows[i].Alert = rows[i].Finished24H >= opts.MinSamples &&
			rows[i].FailureRate >= opts.FailureRateThreshold
	}
	if rows == nil {
		rows = []ChannelRate{}
	}
	snap.Channels = rows
	return nil
}

func deriveAlerts(snap Snapshot) []Alert {
	alerts := []Alert{}
	add := func(level, code, format string, args ...any) {
		alerts = append(alerts, Alert{Level: level, Code: code, Message: fmt.Sprintf(format, args...)})
	}
	for _, svc := range snap.Services {
		switch svc.Status {
		case StatusDown:
			add("critical", svc.Name+"_down", "%s 不可用：%s", svc.Name, svc.Detail)
		case StatusWarn:
			add("warn", svc.Name+"_warn", "%s 异常：%s", svc.Name, svc.Detail)
		}
	}
	hostPct := []struct {
		code  string
		label string
		pct   *float64
	}{
		{"cpu_high", "CPU", snap.Host.CPUPercent},
		{"memory_high", "内存", snap.Host.MemPercent},
		{"disk_high", "磁盘", snap.Host.DiskPercent},
	}
	for _, item := range hostPct {
		if item.pct == nil {
			continue
		}
		switch {
		case *item.pct >= 95:
			add("critical", item.code, "%s 使用率 %.1f%%（≥95%%）", item.label, *item.pct)
		case *item.pct >= 85:
			add("warn", item.code, "%s 使用率 %.1f%%（≥85%%）", item.label, *item.pct)
		}
	}
	if snap.Tasks.Dead > 0 {
		add("warn", "tasks_dead", "死信任务 %d 个，可在平台后台重放", snap.Tasks.Dead)
	}
	if snap.Tasks.Unknown > 0 {
		add("warn", "tasks_unknown", "待核对（unknown）任务 %d 个，重放前须人工核对上游", snap.Tasks.Unknown)
	}
	if snap.Tasks.ExpiredLeases > 0 {
		add("warn", "leases_expired", "%d 个作业租约已过期", snap.Tasks.ExpiredLeases)
	}
	for _, ch := range snap.Channels {
		if ch.Alert {
			add("warn", "channel_failure_rate",
				"渠道 %s（%s）近24h失败率 %.1f%%（%d/%d），达到阈值 %.1f%%",
				ch.Name, ch.Code, ch.FailureRate*100, ch.Failed24H, ch.Finished24H,
				snap.Threshold.FailureRateThreshold*100)
		}
	}
	return alerts
}
