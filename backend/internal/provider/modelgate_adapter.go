package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"agiadmin/backend/internal/modelgate"
	"agiadmin/backend/internal/modelhub"
)

type ModelGateAdapter struct{ vendor modelgate.Vendor }

func NewModelGateAdapter(vendor string) ModelGateAdapter {
	return ModelGateAdapter{vendor: modelgate.Vendor(vendor)}
}
func (a ModelGateAdapter) Type() string { return string(a.vendor) }
func (a ModelGateAdapter) Generate(ctx context.Context, req Request) (Result, error) {
	p, err := modelgate.New(modelgate.Config{Vendor: a.vendor, BaseURL: req.Endpoint, APIKey: modelhub.ResolveSecret(req.SecretRef), Timeout: 5 * time.Minute})
	if err != nil {
		return Result{}, err
	}
	var params struct {
		Size    string `json:"size"`
		Quality string `json:"quality"`
		Style   string `json:"style"`
	}
	_ = json.Unmarshal(req.Params, &params)
	res, err := p.SubmitImage(ctx, modelgate.ImageRequest{Model: req.Model, Prompt: req.Prompt, N: req.Count, Size: params.Size, Quality: params.Quality, Style: params.Style, IdempotencyKey: req.RequestID})
	if err != nil {
		return Result{}, err
	}
	if res.Status == modelgate.TaskPending || res.Status == modelgate.TaskRunning {
		// Poll briefly; long-running relays remain unknown for reconciliation
		// rather than being resubmitted.
		for i := 0; i < 30 && res.TaskID != ""; i++ {
			select {
			case <-ctx.Done():
				return Result{UpstreamTaskID: res.TaskID}, ctx.Err()
			case <-time.After(2 * time.Second):
			}
			res, err = p.QueryImage(ctx, res.TaskID)
			if err != nil {
				return Result{UpstreamTaskID: res.TaskID}, err
			}
			if res.Status == modelgate.TaskSucceeded || res.Status == modelgate.TaskFailed {
				break
			}
		}
	}
	if res.Status == modelgate.TaskFailed {
		return Result{UpstreamTaskID: res.TaskID}, fmt.Errorf("upstream image failed: %s", res.FailureReason)
	}
	outputs := make([]Output, 0, len(res.Images))
	for i, img := range res.Images {
		url := img.URL
		if url == "" && img.B64JSON != "" {
			url = "data:image/png;base64," + img.B64JSON
		}
		outputs = append(outputs, Output{Key: fmt.Sprintf("image-%d", i), URL: url})
	}
	usage, _ := json.Marshal(res.Usage)
	return Result{UpstreamTaskID: res.TaskID, Usage: usage, Outputs: outputs}, nil
}
