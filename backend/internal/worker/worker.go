package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"agiadmin/backend/internal/billing"
	"agiadmin/backend/internal/modelgate"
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
}

type call struct {
	SupplyPerImage string
	RetailPerImage string
	ProviderType   string
	RequestID      string
	Endpoint       string
	SecretRef      string
	Model          string
	Prompt         string
	Params         []byte
	Count          int
}

type payload struct {
	ProviderType   string          `json:"provider_type"`
	Endpoint       string          `json:"endpoint"`
	SecretRef      string          `json:"secret_ref"`
	Prompt         string          `json:"prompt"`
	Params         json.RawMessage `json:"params"`
	RequestedCount int             `json:"requested_count"`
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
		switch modelgate.AcceptanceOf(err) {
		case modelgate.AcceptanceNotAccepted:
			return true, task.RetryOrDead(ctx, r.DB, job.ID, job.LeaseToken, err.Error())
		case modelgate.AcceptanceUnknown:
			return true, task.MarkUnknown(ctx, r.DB, job.ID, job.LeaseToken, err.Error())
		default:
			return true, r.fail(ctx, job, "Provider 调用失败")
		}
	}
	if len(result.Outputs) == 0 || len(result.Outputs) > request.Count {
		return true, r.fail(ctx, job, "Provider 返回结果数量无效")
	}

	outputs := make([]task.Output, 0, len(result.Outputs))
	for _, output := range result.Outputs {
		outputs = append(outputs, task.Output{Key: output.Key, URL: output.URL})
	}
	err = task.CompleteWithResults(ctx, r.DB, job.ID, job.LeaseToken, billing.FinalizeInput{
		Success:      true,
		TenantActual: multiplyDecimal(request.SupplyPerImage, len(result.Outputs)),
		UserActual:   multiplyDecimal(request.RetailPerImage, len(result.Outputs)),
		Usage:        result.Usage,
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
		RequestID      string `gorm:"column:upstream_request_no"`
		Model          string
		SupplyPerImage string
		RetailPerImage string
		Payload        []byte
	}
	if err := r.DB.WithContext(ctx).Raw(`SELECT c.upstream_request_no,JSON_UNQUOTE(JSON_EXTRACT(c.price_snapshot,'$.model')) AS model,JSON_UNQUOTE(JSON_EXTRACT(c.price_snapshot,'$.supply')) AS supply_per_image,JSON_UNQUOTE(JSON_EXTRACT(c.price_snapshot,'$.retail')) AS retail_per_image,j.payload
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
	if raw.Model == "" || data.ProviderType == "" || data.Endpoint == "" || data.Prompt == "" || data.RequestedCount <= 0 {
		return call{}, errors.New("job payload is incomplete")
	}
	return call{
		SupplyPerImage: raw.SupplyPerImage, RetailPerImage: raw.RetailPerImage,
		ProviderType: data.ProviderType,
		RequestID:    raw.RequestID,
		Endpoint:     data.Endpoint,
		SecretRef:    data.SecretRef,
		Model:        raw.Model,
		Prompt:       data.Prompt,
		Params:       data.Params,
		Count:        data.RequestedCount,
	}, nil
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
