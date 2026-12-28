package task

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// Output is one generated asset already uploaded to the tenant's
// object storage by the worker (upload happens before, and outside,
// the completion transaction). URL is the public URL in the tenant
// bucket; ObjectKey/SizeBytes/ContentType describe the stored object.
// The database only ever stores the key and the public URL, never
// base64 payloads or upstream temporary URLs.
type Output struct {
	Key         string
	URL         string
	ObjectKey   string
	SizeBytes   int64
	ContentType string
}

func storeOutputsTx(ctx context.Context, tx *gorm.DB, jobID int64, token string, outputs []Output) error {
	var row struct {
		TenantID      int64
		UserID        int64
		ConsumptionID int64
		ImageTaskID   int64
	}
	if err := tx.WithContext(ctx).Raw(`SELECT j.tenant_id,c.user_id,j.consumption_id,it.id AS image_task_id
FROM ai_task_job j
JOIN consumption_log c ON c.tenant_id=j.tenant_id AND c.task_id=j.task_id AND c.id=j.consumption_id
JOIN image_task it ON it.tenant_id=c.tenant_id AND it.user_id=c.user_id AND it.task_id=c.task_id
WHERE j.id=? AND j.status='running' AND j.lease_token=? AND j.lease_until>UTC_TIMESTAMP(6)`, jobID, token).Scan(&row).Error; err != nil {
		return err
	}
	if row.ConsumptionID == 0 || row.ImageTaskID == 0 {
		return ErrLeaseLost
	}
	seen := make(map[string]struct{}, len(outputs))
	var storedBytes int64
	for index, output := range outputs {
		key := strings.TrimSpace(output.Key)
		if key == "" {
			key = fmt.Sprintf("output-%d", index)
		}
		if len(key) > 128 {
			return errors.New("provider output key exceeds 128 bytes")
		}
		if _, ok := seen[key]; ok {
			return errors.New("provider returned duplicate output keys")
		}
		seen[key] = struct{}{}
		objectKey := strings.TrimSpace(output.ObjectKey)
		if objectKey == "" || strings.TrimSpace(output.URL) == "" {
			// The worker uploads before completing; an output without
			// a stored object must never be persisted as a result.
			return errors.New("output was not uploaded to tenant object storage")
		}
		// Count usage only for newly stored assets so a replayed
		// completion cannot double-count used_bytes.
		var existing struct {
			ObjectKey      string
			TransferStatus string
		}
		if err := tx.WithContext(ctx).Raw(`SELECT object_key,transfer_status FROM task_asset
 WHERE tenant_id=? AND user_id=? AND consumption_id=? AND output_key=?`,
			row.TenantID, row.UserID, row.ConsumptionID, key).Scan(&existing).Error; err != nil {
			return err
		}
		alreadyStored := existing.TransferStatus == "done" && existing.ObjectKey == objectKey
		if err := tx.Exec(`INSERT INTO task_asset
 (tenant_id,user_id,consumption_id,output_key,source_url,object_key,transfer_status,size_bytes,content_type)
 VALUES (?,?,?,?,?,?,'done',?,?)
 ON DUPLICATE KEY UPDATE source_url=VALUES(source_url),object_key=VALUES(object_key),
  transfer_status='done',size_bytes=VALUES(size_bytes),content_type=VALUES(content_type)`,
			row.TenantID, row.UserID, row.ConsumptionID, key, output.URL, objectKey,
			output.SizeBytes, output.ContentType).Error; err != nil {
			return err
		}
		if !alreadyStored {
			storedBytes += output.SizeBytes
		}
		var assetID int64
		if err := tx.Table("task_asset").Select("id").
			Where("tenant_id=? AND user_id=? AND consumption_id=? AND output_key=?", row.TenantID, row.UserID, row.ConsumptionID, key).
			Scan(&assetID).Error; err != nil {
			return err
		}
		if assetID == 0 {
			return errors.New("stored task asset id missing")
		}
		if err := tx.Exec(`INSERT INTO image_result (tenant_id,user_id,image_task_id,output_index,asset_id)
 VALUES (?,?,?,?,?) ON DUPLICATE KEY UPDATE asset_id=VALUES(asset_id)`,
			row.TenantID, row.UserID, row.ImageTaskID, index, assetID).Error; err != nil {
			return err
		}
	}
	if storedBytes > 0 {
		if err := tx.Exec(`INSERT INTO tenant_storage_config (tenant_id,used_bytes) VALUES (?,?)
 ON DUPLICATE KEY UPDATE used_bytes=used_bytes+VALUES(used_bytes)`,
			row.TenantID, storedBytes).Error; err != nil {
			return err
		}
	}
	return nil
}
