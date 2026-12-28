package worker

import (
	"context"
	"errors"
	"fmt"
	"time"

	"agiadmin/backend/internal/objectstorage"
	"agiadmin/backend/internal/provider"
	"agiadmin/backend/internal/task"
	"agiadmin/backend/internal/tenantstorage"
)

// uploadOutputs materializes provider outputs (data URL or hosted
// URL) and uploads them to the tenant's own bucket BEFORE the
// completion transaction opens: network I/O never runs inside the
// billing transaction, and the deterministic object key
// (tenant/task/output) makes a re-upload overwrite instead of
// duplicating. Only the object key and public URL reach the database
// (task_asset), never base64 payloads.
//
// The upstream has already accepted (and billed) the generation at
// this point, so a storage failure must not requeue the provider job
// (that would regenerate and double-charge supply). Transient errors
// are retried in place; a persistent failure returns an error and the
// caller parks the task as unknown with points frozen, exactly like
// an unusable provider result.
func (r Runner) uploadOutputs(ctx context.Context, job task.Job, outputs []provider.Output) ([]task.Output, error) {
	cfg, err := tenantstorage.Load(ctx, r.DB, job.TenantID, r.TokenKey)
	if err != nil {
		return nil, err
	}
	if !cfg.Configured() {
		return nil, errors.New("tenant object storage is not configured")
	}
	client := objectstorage.NewClient(cfg.Config)
	stored := make([]task.Output, 0, len(outputs))
	for index, output := range outputs {
		var lastErr error
		var result task.Output
		for attempt := 0; attempt < 3; attempt++ {
			if attempt > 0 {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(time.Duration(attempt) * 2 * time.Second):
				}
			}
			result, lastErr = uploadOne(ctx, client, job, index, output)
			if lastErr == nil {
				break
			}
		}
		if lastErr != nil {
			return nil, fmt.Errorf("storing output %d: %w", index, lastErr)
		}
		stored = append(stored, result)
	}
	return stored, nil
}

func uploadOne(ctx context.Context, client *objectstorage.Client, job task.Job, index int, output provider.Output) (task.Output, error) {
	data, contentType, err := objectstorage.FetchOutput(ctx, output.URL)
	if err != nil {
		return task.Output{}, err
	}
	key := fmt.Sprintf("tenant-%d/task-%d/output-%d.%s",
		job.TenantID, job.TaskID, index, objectstorage.ExtensionForContentType(contentType))
	publicURL, err := client.Upload(ctx, key, data, contentType)
	if err != nil {
		return task.Output{}, err
	}
	return task.Output{
		Key:         output.Key,
		URL:         publicURL,
		ObjectKey:   key,
		SizeBytes:   int64(len(data)),
		ContentType: contentType,
	}, nil
}
