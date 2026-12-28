package task

import (
	"context"
	"encoding/json"
	"time"

	"gorm.io/gorm"
)

type Result struct {
	OutputIndex    int    `json:"output_index"`
	TransferStatus string `json:"transfer_status"`
	ObjectKey      string `json:"object_key,omitempty"`
	// URL is the public URL in the tenant's own bucket once the
	// asset is stored (transfer_status=done).
	URL string `json:"url,omitempty"`
}

type Detail struct {
	ID              int64           `json:"id"`
	TaskNo          string          `json:"task_no"`
	AppCode         string          `json:"app_code"`
	Status          string          `json:"status"`
	Progress        int             `json:"progress"`
	EstimatedPoints string          `json:"estimated_points"`
	ActualPoints    string          `json:"actual_points"`
	CreatedAt       time.Time       `json:"created_at"`
	FinishedAt      *time.Time      `json:"finished_at,omitempty"`
	Prompt          string          `json:"prompt"`
	Params          json.RawMessage `json:"params"`
	RequestedCount  int             `json:"requested_count"`
	SpecID          int64           `json:"spec_id"`
	Model           string          `json:"model"`
	RetailPoints    string          `json:"retail_points"`
	BillingStatus   string          `json:"billing_status"`
	Results         []Result        `json:"results"`
}

func DetailByNo(ctx context.Context, db *gorm.DB, tenantID, userID int64, taskNo string) (Detail, error) {
	var row struct {
		ID              int64
		TaskNo          string
		AppCode         string
		Status          string
		Progress        int
		EstimatedPoints string
		ActualPoints    string
		CreatedAt       time.Time
		FinishedAt      *time.Time
		Prompt          string
		Params          []byte
		RequestedCount  int
		SpecID          int64
		Model           string
		RetailPoints    string
		BillingStatus   string
	}
	query := db.WithContext(ctx).Raw(`SELECT t.id,t.task_no,t.app_code,t.status,t.progress,
 t.estimated_points,t.actual_points,t.created_at,t.finished_at,it.prompt,it.params,it.requested_count,
 c.spec_id,JSON_UNQUOTE(JSON_EXTRACT(c.price_snapshot,'$.model')) AS model,
 JSON_UNQUOTE(JSON_EXTRACT(c.price_snapshot,'$.retail')) AS retail_points,c.billing_status
 FROM ai_task t
 JOIN image_task it ON it.tenant_id=t.tenant_id AND it.user_id=t.user_id AND it.task_id=t.id
 JOIN consumption_log c ON c.tenant_id=t.tenant_id AND c.task_id=t.id
 WHERE t.tenant_id=? AND t.user_id=? AND t.task_no=? ORDER BY c.id LIMIT 1`, tenantID, userID, taskNo).Scan(&row)
	if query.Error != nil {
		return Detail{}, query.Error
	}
	if row.TaskNo == "" {
		return Detail{}, gorm.ErrRecordNotFound
	}
	detail := Detail{
		ID: row.ID, TaskNo: row.TaskNo, AppCode: row.AppCode, Status: row.Status, Progress: row.Progress,
		EstimatedPoints: row.EstimatedPoints, ActualPoints: row.ActualPoints, CreatedAt: row.CreatedAt,
		FinishedAt: row.FinishedAt, Prompt: row.Prompt, RequestedCount: row.RequestedCount, SpecID: row.SpecID,
		Model: row.Model, RetailPoints: multiplyPoints(row.RetailPoints, row.RequestedCount), BillingStatus: row.BillingStatus, Results: []Result{},
	}
	if len(row.Params) == 0 {
		detail.Params = json.RawMessage(`{}`)
	} else {
		detail.Params = json.RawMessage(row.Params)
	}
	if err := db.WithContext(ctx).Raw(`SELECT r.output_index,a.transfer_status,a.object_key,CASE WHEN a.transfer_status='done' THEN a.source_url ELSE '' END AS url
 FROM image_result r JOIN task_asset a ON a.tenant_id=r.tenant_id AND a.user_id=r.user_id AND a.id=r.asset_id
 WHERE r.tenant_id=? AND r.user_id=? AND r.image_task_id=(SELECT id FROM image_task WHERE tenant_id=? AND user_id=? AND task_id=? LIMIT 1)
 ORDER BY r.output_index`, tenantID, userID, tenantID, userID, detail.ID).Scan(&detail.Results).Error; err != nil {
		return Detail{}, err
	}
	return detail, nil
}
