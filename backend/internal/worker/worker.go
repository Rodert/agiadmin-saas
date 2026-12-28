package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"agiadmin/backend/internal/billing"
	"agiadmin/backend/internal/modelgate"
	"agiadmin/backend/internal/modelhub"
	"agiadmin/backend/internal/provider"
	"agiadmin/backend/internal/task"
	"gorm.io/gorm"
)

const providerTimeout = time.Minute

type Runner struct {
	DB           *gorm.DB
	Providers    *provider.Registry
	Log          *slog.Logger
	PollInterval time.Duration
	// TokenKey decrypts tenant object-storage secrets (same
	// TOKEN_SECRET the API server uses).
	TokenKey []byte
}

type call struct {
	SupplyPerImage  string
	RetailPerImage  string
	BillingMode     string
	PriceJSON       string
	SupplyPriceJSON string
	TenantReserved  string
	UserReserved    string
	ProviderType    string
	RequestID       string
	Endpoint        string
	SecretRef       string
	Model           string // upstream model name
	PublicModel     string
	SpecID          int64
	TriedSpecIDs    []int64
	Prompt          string
	Params          []byte
	Count           int
}

type payload struct {
	ProviderType   string          `json:"provider_type"`
	Endpoint       string          `json:"endpoint"`
	SecretRef      string          `json:"secret_ref"`
	Prompt         string          `json:"prompt"`
	Params         json.RawMessage `json:"params"`
	SpecID         int64           `json:"spec_id"`
	PublicModel    string          `json:"public_model"`
	UpstreamModel  string          `json:"upstream_model"`
	TriedSpecIDs   []int64         `json:"tried_spec_ids"`
	RequestedCount int             `json:"requested_count"`
	ConsumeNo      string          `json:"consume_no"`
}

func (r Runner) Run(ctx context.Context) error {
	interval := r.PollInterval
	if interval <= 0 {
		interval = time.Second
	}
	for {
		processed, err := r.ProcessOnce(ctx)
		if err != nil {
			r.logger().Error("worker_iteration_failed", "error", err)
		}
		if processed && err == nil {
			continue
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
}

func (r Runner) ProcessOnce(ctx context.Context) (bool, error) {
	job, err := task.Claim(ctx, r.DB)
	if errors.Is(err, task.ErrNoJob) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	r.logger().Info("worker_job_claimed", "job_id", job.ID, "task_id", job.TaskID)

	request, err := r.loadCall(ctx, job)
	if err != nil {
		return true, r.fail(ctx, job, "加载任务参数失败")
	}
	adapter, ok := r.Providers.Get(request.ProviderType)
	if !ok {
		return true, r.fail(ctx, job, "未配置 Provider: "+request.ProviderType)
	}
	if request.Count <= 0 {
		return true, r.fail(ctx, job, "任务请求数量无效")
	}

	heartbeatDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-heartbeatDone:
				return
			case <-ticker.C:
				_ = task.Heartbeat(ctx, r.DB, job.ID, job.LeaseToken)
			}
		}
	}()
	defer close(heartbeatDone)
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	result, err := adapter.Generate(callCtx, provider.Request{
		RequestID: request.RequestID,
		Endpoint:  request.Endpoint,
		SecretRef: request.SecretRef,
		Model:     request.Model,
		Prompt:    request.Prompt,
		Params:    request.Params,
		Count:     request.Count,
	})
	cancel()
	if err != nil {
		_ = modelhub.ReportRouteFailure(ctx, r.DB, request.SpecID)
		switch modelgate.AcceptanceOf(err) {
		case modelgate.AcceptanceNotAccepted:
			// Definitely not accepted upstream: fail over to another
			// channel for the retry. Points stay frozen, never re-charged.
			r.failover(ctx, job, request)
			return true, task.RetryOrDead(ctx, r.DB, job.ID, job.LeaseToken, err.Error())
		default:
			// AcceptanceUnknown or AcceptanceAccepted: the upstream may
			// have taken (and billed) the job. Park as unknown and keep
			// points frozen for reconciliation; never release or resubmit.
			return true, task.MarkUnknown(ctx, r.DB, job.ID, job.LeaseToken, err.Error())
		}
	}
	_ = modelhub.ReportRouteSuccess(ctx, r.DB, request.SpecID)
	if len(result.Outputs) == 0 || len(result.Outputs) > request.Count {
		// The upstream accepted and answered; an unusable result count is
		// unknown, not a definite failure: keep points frozen.
		return true, task.MarkUnknown(ctx, r.DB, job.ID, job.LeaseToken, "Provider 返回结果数量无效")
	}

	// Upload to the tenant bucket outside the completion transaction.
	// Failure here parks the task as unknown (points stay frozen):
	// the upstream already billed this generation, so requeueing
	// would regenerate and double-charge supply.
	outputs, err := r.uploadOutputs(ctx, job, result.Outputs)
	if err != nil {
		r.logger().Error("worker_output_store_failed", "job_id", job.ID, "task_id", job.TaskID, "error", err)
		reason := "对象存储转存失败: " + err.Error()
		if runes := []rune(reason); len(runes) > 400 {
			reason = string(runes[:400])
		}
		return true, task.MarkUnknown(ctx, r.DB, job.ID, job.LeaseToken, reason)
	}
	tenantActual, userActual := imageActuals(request, result.Usage, len(result.Outputs))
	err = task.CompleteWithResults(ctx, r.DB, job.ID, job.LeaseToken, billing.FinalizeInput{
		Success:      true,
		TenantActual: tenantActual,
		UserActual:   userActual,
		Usage:        result.Usage,
		Quantity:     len(result.Outputs),
	}, outputs)
	if errors.Is(err, task.ErrLeaseLost) {
		return true, nil
	}
	if err != nil {
		return true, err
	}
	r.logger().Info("worker_job_completed", "job_id", job.ID, "task_id", job.TaskID, "outputs", len(outputs))
	return true, nil
}

func (r Runner) loadCall(ctx context.Context, job task.Job) (call, error) {
	var data payload
	var raw struct {
		RequestID       string `gorm:"column:upstream_request_no"`
		Model           string
		SupplyPerImage  string
		RetailPerImage  string
		BillingMode     string
		PriceJSON       string
		SupplyPriceJSON string
		TenantReserved  string
		UserReserved    string
		Payload         []byte
	}
	if err := r.DB.WithContext(ctx).Raw(`SELECT c.upstream_request_no,JSON_UNQUOTE(JSON_EXTRACT(c.price_snapshot,'$.model')) AS model,JSON_UNQUOTE(JSON_EXTRACT(c.price_snapshot,'$.supply')) AS supply_per_image,JSON_UNQUOTE(JSON_EXTRACT(c.price_snapshot,'$.retail')) AS retail_per_image,c.billing_mode,COALESCE(JSON_UNQUOTE(JSON_EXTRACT(c.price_snapshot,'$.price_json')),'{}') AS price_json,COALESCE(JSON_UNQUOTE(JSON_EXTRACT(c.price_snapshot,'$.supply_price_json')),'{}') AS supply_price_json,c.tenant_reserved,c.user_reserved,j.payload
FROM ai_task_job j
JOIN consumption_log c ON c.tenant_id=j.tenant_id AND c.task_id=j.task_id AND c.id=j.consumption_id
WHERE j.id=?`, job.ID).Scan(&raw).Error; err != nil {
		return call{}, err
	}
	if raw.RequestID == "" {
		return call{}, gorm.ErrRecordNotFound
	}
	if err := json.Unmarshal(raw.Payload, &data); err != nil {
		return call{}, err
	}
	if len(data.Params) == 0 {
		data.Params = json.RawMessage(`{}`)
	}
	upstreamModel := data.UpstreamModel
	if upstreamModel == "" {
		upstreamModel = raw.Model
	}
	publicModel := data.PublicModel
	if publicModel == "" {
		publicModel = raw.Model
	}
	if upstreamModel == "" || data.ProviderType == "" || data.Endpoint == "" || data.Prompt == "" || data.RequestedCount <= 0 {
		return call{}, errors.New("job payload is incomplete")
	}
	return call{
		SupplyPerImage: raw.SupplyPerImage, RetailPerImage: raw.RetailPerImage,
		BillingMode: raw.BillingMode, PriceJSON: raw.PriceJSON, SupplyPriceJSON: raw.SupplyPriceJSON,
		TenantReserved: raw.TenantReserved, UserReserved: raw.UserReserved,
		ProviderType: data.ProviderType,
		RequestID:    raw.RequestID,
		Endpoint:     data.Endpoint,
		SecretRef:    data.SecretRef,
		Model:        upstreamModel,
		PublicModel:  publicModel,
		SpecID:       data.SpecID,
		TriedSpecIDs: data.TriedSpecIDs,
		Prompt:       data.Prompt,
		Params:       data.Params,
		Count:        data.RequestedCount,
	}, nil
}

// failover re-points a not-accepted job at the next route for the same
// public model, recording the switch on the call detail row. The frozen
// supply/retail amounts do not change.
func (r Runner) failover(ctx context.Context, job task.Job, request call) {
	if request.PublicModel == "" {
		return
	}
	tried := request.TriedSpecIDs
	if request.SpecID > 0 && !slices.Contains(tried, request.SpecID) {
		tried = append(tried, request.SpecID)
	}
	route, err := modelhub.PickRoute(ctx, r.DB, modelhub.Query{
		AppCode: "image", PublicModel: request.PublicModel, ExcludeSpecIDs: tried,
	})
	if err != nil {
		return // no other channel; retry keeps the current route
	}
	var raw struct{ Payload []byte }
	if err := r.DB.WithContext(ctx).Raw(`SELECT payload FROM ai_task_job WHERE id=?`, job.ID).Scan(&raw).Error; err != nil {
		return
	}
	var data payload
	if json.Unmarshal(raw.Payload, &data) != nil {
		return
	}
	data.ProviderType = route.ProviderType
	data.Endpoint = route.Endpoint
	data.SecretRef = route.SecretRef
	data.SpecID = route.SpecID
	data.UpstreamModel = route.UpstreamModel
	data.TriedSpecIDs = append(tried, route.SpecID)
	updated, err := json.Marshal(data)
	if err != nil {
		return
	}
	attempts, _ := json.Marshal(routeAttempts(data.TriedSpecIDs, route))
	_ = r.DB.WithContext(ctx).Exec(`UPDATE ai_task_job SET payload=? WHERE id=?`, updated, job.ID).Error
	_ = r.DB.WithContext(ctx).Exec(`UPDATE consumption_log
	 SET channel_id=?,spec_id=?,upstream_model=?,route_attempts=?,
	     price_snapshot=JSON_SET(price_snapshot,'$.spec_id',?,'$.channel_id',?,'$.upstream_model',?)
	 WHERE tenant_id=? AND task_id=?`,
		route.ChannelID, route.SpecID, route.UpstreamModel, attempts,
		route.SpecID, route.ChannelID, route.UpstreamModel, job.TenantID, job.TaskID).Error
	r.logger().Info("worker_route_failover", "job_id", job.ID, "spec_id", route.SpecID, "channel_id", route.ChannelID)
}

func routeAttempts(tried []int64, next modelhub.Route) []modelhub.RouteAttempt {
	attempts := make([]modelhub.RouteAttempt, 0, len(tried))
	for _, specID := range tried {
		result := "failed"
		attempt := modelhub.RouteAttempt{SpecID: specID, Result: result}
		if specID == next.SpecID {
			attempt.ChannelID = next.ChannelID
			attempt.UpstreamModel = next.UpstreamModel
			attempt.Result = "pending"
		}
		attempts = append(attempts, attempt)
	}
	return attempts
}

func (r Runner) fail(ctx context.Context, job task.Job, reason string) error {
	r.logger().Warn("worker_job_failed", "job_id", job.ID, "task_id", job.TaskID, "reason", reason)
	return task.Fail(ctx, r.DB, job.ID, job.LeaseToken, reason)
}

func (r Runner) logger() *slog.Logger {
	if r.Log != nil {
		return r.Log
	}
	return slog.Default()
}

func multiplyDecimal(value string, count int) string {
	var v float64
	fmt.Sscanf(value, "%f", &v)
	return fmt.Sprintf("%.0f", v*float64(count))
}

// imageActuals settles an image call: per_image charges the flat price per
// delivered image; usage charges the upstream-reported token usage, capped
// at the reserve. A missing usage report settles at the reserve scaled by
// delivered/requested images.
func imageActuals(request call, usageRaw json.RawMessage, delivered int) (tenant, user string) {
	if request.BillingMode != modelhub.BillingUsage {
		return multiplyDecimal(request.SupplyPerImage, delivered),
			multiplyDecimal(request.RetailPerImage, delivered)
	}
	var usageMap map[string]any
	_ = json.Unmarshal(usageRaw, &usageMap)
	usage := modelhub.UsageFromMap(usageMap)
	if usage.Total() == 0 {
		if request.Count > 0 && delivered < request.Count {
			return scalePoints(request.TenantReserved, delivered, request.Count),
				scalePoints(request.UserReserved, delivered, request.Count)
		}
		return request.TenantReserved, request.UserReserved
	}
	pricing := modelhub.ParseChatPrice(modelhub.BillingUsage, request.SupplyPerImage, request.RetailPerImage, request.PriceJSON, request.SupplyPriceJSON)
	retail, supply := modelhub.PriceUsage(pricing, usage)
	return capPoints(supply, request.TenantReserved), capPoints(retail, request.UserReserved)
}

func capPoints(value float64, reserved string) string {
	var capValue float64
	fmt.Sscanf(reserved, "%f", &capValue)
	if value > capValue {
		value = capValue
	}
	return fmt.Sprintf("%.0f", value)
}

func scalePoints(reserved string, delivered, requested int) string {
	var value float64
	fmt.Sscanf(reserved, "%f", &value)
	return fmt.Sprintf("%.0f", value*float64(delivered)/float64(requested))
}
