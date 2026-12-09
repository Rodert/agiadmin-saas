package task

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"slices"
	"strings"
	"time"

	"agiadmin/backend/internal/app"
	"agiadmin/backend/internal/modelhub"
	"agiadmin/backend/internal/moderation"
	driver "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrInput            = errors.New("invalid image task input")
	ErrConflict         = errors.New("submission key conflicts with an existing task")
	ErrInsufficient     = errors.New("insufficient points")
	ErrAppUnavailable   = errors.New("image application is unavailable")
	ErrDuplicateReceipt = errors.New("duplicate submission receipt")
)

type SubmitImageInput struct {
	TenantID       int64
	UserID         int64
	APIKeyID       int64 // 0 for session auth; quota charged atomically here
	IdempotencyKey string
	Prompt         string
	Params         json.RawMessage
	SpecID         int64
	RequestedCount int
}

type Submission struct {
	TaskNo         string `json:"task_no"`
	Status         string `json:"status"`
	Progress       int    `json:"progress"`
	SpecID         int64  `json:"spec_id"`
	Model          string `json:"model"`
	RequestedCount int    `json:"requested_count"`
	RetailPoints   string `json:"retail_points"`
	BillingMode    string `json:"billing_mode"`
	Created        bool   `json:"created"`
}

type lockedAccount struct {
	ID              int64
	AvailablePoints string
	FrozenPoints    string
}

type existingSubmissionError struct{}

func (existingSubmissionError) Error() string { return ErrDuplicateReceipt.Error() }

// SubmitImage accepts one image-generation request and reserves both sides of
// the points ledger in the same transaction as the task records.
func SubmitImage(ctx context.Context, db *gorm.DB, in SubmitImageInput) (Submission, error) {
	if err := validateInput(&in); err != nil {
		return Submission{}, err
	}
	// Content moderation before the reserve transaction: a hit
	// rejects outright — no task, no freeze, no charge. The HTTP
	// layer maps *moderation.BlockedError to content_blocked.
	review, err := moderation.New(db).Check(ctx, in.TenantID, in.UserID, moderation.SceneImage, in.Prompt)
	if err != nil {
		return Submission{}, err
	}
	if review.Blocked {
		return Submission{}, &moderation.BlockedError{Result: review}
	}
	params, err := normalizeJSON(in.Params)
	if err != nil {
		return Submission{}, ErrInput
	}
	payload := struct {
		Prompt         string          `json:"prompt"`
		Params         json.RawMessage `json:"params"`
		SpecID         int64           `json:"spec_id"`
		RequestedCount int             `json:"requested_count"`
	}{in.Prompt, params, in.SpecID, in.RequestedCount}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return Submission{}, err
	}
	keyHash := sha256.Sum256([]byte(in.IdempotencyKey))
	payloadHash := sha256.Sum256(payloadBytes)

	var result Submission
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing struct {
			PayloadHash []byte
			TaskID      int64
		}
		prior := tx.Table("submission_receipt").Select("payload_hash,task_id").
			Where("tenant_id=? AND user_id=? AND operation=? AND key_hash=?", in.TenantID, in.UserID, "image.generate", keyHash[:]).Take(&existing)
		if prior.Error != nil && !errors.Is(prior.Error, gorm.ErrRecordNotFound) {
			return prior.Error
		}
		if prior.RowsAffected != 0 {
			if !equalBytes(existing.PayloadHash, payloadHash[:]) {
				return ErrConflict
			}
			var err error
			result, err = loadSubmission(ctx, tx, in.TenantID, in.UserID, existing.TaskID)
			return err
		}

		// The user picked a model from the deduplicated list; the model hub
		// scheduler chooses which channel actually serves it.
		publicModel, err := modelhub.ImagePublicModel(ctx, tx, in.SpecID)
		if err != nil {
			if errors.Is(err, modelhub.ErrNoRoute) {
				return ErrInput
			}
			return err
		}
		q, err := modelhub.PickImageRoute(ctx, tx, in.TenantID, publicModel, nil)
		if err != nil {
			if errors.Is(err, modelhub.ErrNoRoute) {
				return ErrInput
			}
			return err
		}
		if q.MaxQuantity < in.RequestedCount {
			return ErrInput
		}

		var tenantRow lockedAccount
		if err := tx.Table("tenant").Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id,available_points,frozen_points").Where("id=? AND status='active' AND (contract_expires_at IS NULL OR contract_expires_at>UTC_TIMESTAMP(6))", in.TenantID).Take(&tenantRow).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAppUnavailable
			}
			return err
		}
		var concurrent struct {
			PayloadHash []byte
			TaskID      int64
		}
		lockedReceipt := tx.Raw(`SELECT payload_hash,task_id FROM submission_receipt
 WHERE tenant_id=? AND user_id=? AND operation=? AND key_hash=? FOR UPDATE`, in.TenantID, in.UserID, "image.generate", keyHash[:]).Scan(&concurrent)
		if lockedReceipt.Error != nil {
			return lockedReceipt.Error
		}
		if lockedReceipt.RowsAffected != 0 {
			if !equalBytes(concurrent.PayloadHash, payloadHash[:]) {
				return ErrConflict
			}
			var err error
			result, err = loadSubmission(ctx, tx, in.TenantID, in.UserID, concurrent.TaskID)
			return err
		}

		allowedApps, err := app.ForUser(ctx, tx, in.TenantID, in.UserID)
		if err != nil {
			return err
		}
		if !slices.Contains(allowedApps, "image") {
			return ErrAppUnavailable
		}

		var userRow lockedAccount
		if err := tx.Table("user").Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id,available_points,frozen_points").Where("tenant_id=? AND id=? AND status='active'", in.TenantID, in.UserID).Take(&userRow).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAppUnavailable
			}
			return err
		}
		// per_image reserves the flat per-image price; usage reserves a
		// token estimate and settles on the upstream-reported usage.
		supplyTotal := multiplyPoints(q.Supply, in.RequestedCount)
		retailTotal := multiplyPoints(q.Retail, in.RequestedCount)
		if q.BillingMode == modelhub.BillingUsage {
			pricing := modelhub.ParseChatPrice(q.BillingMode, q.Supply, q.Retail, q.PriceJSON, q.SupplyPriceJSON)
			retailEst, supplyEst := modelhub.EstimateImageUsagePoints(pricing, len(in.Prompt), in.RequestedCount)
			supplyTotal = formatPoints(supplyEst)
			retailTotal = formatPoints(retailEst)
		}
		if comparePoints(tenantRow.AvailablePoints, supplyTotal) < 0 || comparePoints(userRow.AvailablePoints, retailTotal) < 0 {
			return ErrInsufficient
		}
		if in.APIKeyID > 0 {
			// Atomic API-key quota deduction inside the reserve
			// transaction: concurrent submissions cannot overspend it,
			// and a later failure rolls the charge back with the task.
			result := tx.Exec(`UPDATE api_key SET used_points=used_points+? WHERE id=? AND tenant_id=? AND user_id=? AND status='active' AND (quota_points IS NULL OR used_points+?<=quota_points)`,
				retailTotal, in.APIKeyID, in.TenantID, in.UserID, retailTotal)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return ErrInsufficient
			}
		}

		upstreamRequestNo := newID("req")
		taskNo := newID("task")
		consumeNo := newID("consume")
		priceSnapshot, err := json.Marshal(map[string]any{
			"spec_id": q.SpecID, "channel_id": q.ChannelID, "spec_code": q.SpecCode,
			"model": q.PublicModel, "upstream_model": q.UpstreamModel, "meter_unit": modelhub.MeterUnitFor(q.BillingMode), "supply": q.Supply, "retail": q.Retail,
			"billing_mode": q.BillingMode, "price_json": q.PriceJSON, "supply_price_json": q.SupplyPriceJSON,
			"requested_count": in.RequestedCount,
		})
		if err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO ai_task
 (task_no,tenant_id,user_id,app_code,operation,business_table,status,progress,estimated_points)
 VALUES (?,?,?,'image','generate','image_task','queued',0,?)`, taskNo, in.TenantID, in.UserID, retailTotal).Error; err != nil {
			return err
		}
		var taskID int64
		if err := tx.Raw("SELECT id FROM ai_task WHERE task_no=?", taskNo).Scan(&taskID).Error; err != nil {
			return err
		}
		if taskID == 0 {
			return errors.New("created task id missing")
		}
		if err := tx.Exec(`INSERT INTO image_task (tenant_id,user_id,task_id,prompt,params,requested_count)
 VALUES (?,?,?,?,?,?)`, in.TenantID, in.UserID, taskID, in.Prompt, params, in.RequestedCount).Error; err != nil {
			return err
		}
		var imageTaskID int64
		if err := tx.Raw("SELECT id FROM image_task WHERE task_id=?", taskID).Scan(&imageTaskID).Error; err != nil {
			return err
		}
		if err := tx.Exec("UPDATE ai_task SET business_id=? WHERE id=?", imageTaskID, taskID).Error; err != nil {
			return err
		}
		attemptsJSON, _ := json.Marshal([]modelhub.RouteAttempt{{SpecID: q.SpecID, ChannelID: q.ChannelID, UpstreamModel: q.UpstreamModel, Result: "pending"}})
		if err := tx.Exec(`INSERT INTO consumption_log
 (consume_no,tenant_id,user_id,task_id,call_key,channel_id,spec_id,api_key_id,app_code,public_model,upstream_model,
  billing_mode,request_id,route_attempts,quantity,upstream_request_no,price_snapshot,tenant_reserved,user_reserved)
 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, consumeNo, in.TenantID, in.UserID, taskID, "image", q.ChannelID, q.SpecID, nullableAPIKey(in.APIKeyID),
			"image", q.PublicModel, q.UpstreamModel, q.BillingMode, consumeNo, attemptsJSON, in.RequestedCount, upstreamRequestNo, priceSnapshot, supplyTotal, retailTotal).Error; err != nil {
			return err
		}
		var consumptionID int64
		if err := tx.Raw("SELECT id FROM consumption_log WHERE consume_no=?", consumeNo).Scan(&consumptionID).Error; err != nil {
			return err
		}
		if err := reserveAccount(tx, in.TenantID, "tenant", in.TenantID, supplyTotal, tenantRow.AvailablePoints, tenantRow.FrozenPoints, consumptionID, consumeNo); err != nil {
			return err
		}
		if err := reserveAccount(tx, in.TenantID, "user", in.UserID, retailTotal, userRow.AvailablePoints, userRow.FrozenPoints, consumptionID, consumeNo); err != nil {
			return err
		}
		if err := tx.Exec("UPDATE tenant SET available_points=?,frozen_points=frozen_points+? WHERE id=?", subtractPoints(tenantRow.AvailablePoints, supplyTotal), supplyTotal, in.TenantID).Error; err != nil {
			return err
		}
		if err := tx.Exec("UPDATE user SET available_points=?,frozen_points=frozen_points+? WHERE tenant_id=? AND id=?", subtractPoints(userRow.AvailablePoints, retailTotal), retailTotal, in.TenantID, in.UserID).Error; err != nil {
			return err
		}
		jobPayload, err := json.Marshal(map[string]any{"provider_type": q.ProviderType, "endpoint": q.Endpoint, "secret_ref": q.SecretRef, "prompt": in.Prompt, "params": json.RawMessage(params), "spec_id": q.SpecID, "public_model": q.PublicModel, "upstream_model": q.UpstreamModel, "tried_spec_ids": []int64{q.SpecID}, "requested_count": in.RequestedCount, "consume_no": consumeNo})
		if err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO ai_task_job
 (job_key,tenant_id,task_id,consumption_id,stage,status,payload)
 VALUES (?, ?, ?, ?, 'provider', 'pending', ?)`, "provider:"+consumeNo, in.TenantID, taskID, consumptionID, jobPayload).Error; err != nil {
			return err
		}
		eventDetail, _ := json.Marshal(map[string]any{"spec_id": q.SpecID, "requested_count": in.RequestedCount})
		if err := tx.Exec(`INSERT INTO task_event (tenant_id,task_id,consumption_id,actor,event_type,channel_id,detail)
 VALUES (?,?,?,'user','accepted',?,?)`, in.TenantID, taskID, consumptionID, q.ChannelID, eventDetail).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO submission_receipt (tenant_id,user_id,operation,key_hash,payload_hash,task_id)
 VALUES (?,?,?,?,?,?)`, in.TenantID, in.UserID, "image.generate", keyHash[:], payloadHash[:], taskID).Error; err != nil {
			var duplicate *driver.MySQLError
			if errors.As(err, &duplicate) && duplicate.Number == 1062 {
				return existingSubmissionError{}
			}
			return err
		}
		result = Submission{TaskNo: taskNo, Status: "queued", Progress: 0, SpecID: q.SpecID, Model: q.PublicModel, RequestedCount: in.RequestedCount, RetailPoints: retailTotal, Created: true}
		return nil
	})
	var duplicate existingSubmissionError
	if errors.As(err, &duplicate) {
		var receipt struct {
			PayloadHash []byte
			TaskID      int64
		}
		if queryErr := db.WithContext(ctx).Table("submission_receipt").Select("payload_hash,task_id").Where("tenant_id=? AND user_id=? AND operation=? AND key_hash=?", in.TenantID, in.UserID, "image.generate", keyHash[:]).Take(&receipt).Error; queryErr != nil {
			return Submission{}, queryErr
		}
		if !equalBytes(receipt.PayloadHash, payloadHash[:]) {
			return Submission{}, ErrConflict
		}
		return loadSubmission(ctx, db, in.TenantID, in.UserID, receipt.TaskID)
	}
	return result, err
}

func validateInput(in *SubmitImageInput) error {
	in.IdempotencyKey = strings.TrimSpace(in.IdempotencyKey)
	in.Prompt = strings.TrimSpace(in.Prompt)
	if in.TenantID <= 0 || in.UserID <= 0 || len(in.IdempotencyKey) < 8 || len(in.IdempotencyKey) > 128 || in.Prompt == "" || len(in.Prompt) > 20000 || in.SpecID <= 0 || in.RequestedCount <= 0 || in.RequestedCount > 64 {
		return ErrInput
	}
	if len(in.Params) > 64*1024 || (len(in.Params) > 0 && !json.Valid(in.Params)) {
		return ErrInput
	}
	return nil
}

func normalizeJSON(raw []byte) (json.RawMessage, error) {
	if len(raw) == 0 {
		return json.RawMessage(`{}`), nil
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, ErrInput
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return canonical, nil
}

func reserveAccount(tx *gorm.DB, tenantID int64, accountType string, accountID int64, amount, available, frozen string, consumptionID int64, consumeNo string) error {
	if err := tx.Exec(`INSERT INTO point_log
 (tenant_id,account_type,account_id,source_type,source_no,entry_type,consumption_id,
 available_before,available_delta,available_after,frozen_before,frozen_delta,frozen_after,actor_type,reason)
 VALUES (?,?,?,?,?,'reserve',?,?,?,?,?,?,?, 'system','生图预占')`, tenantID, accountType, accountID, "consumption", consumeNo, consumptionID, available, negatePoints(amount), subtractPoints(available, amount), frozen, amount, addPoints(frozen, amount)).Error; err != nil {
		return err
	}
	return nil
}

func loadSubmission(ctx context.Context, db *gorm.DB, tenantID, userID, taskID int64) (Submission, error) {
	var result Submission
	err := db.WithContext(ctx).Raw(`SELECT t.task_no,t.status,t.progress,it.requested_count,
 c.spec_id,JSON_UNQUOTE(JSON_EXTRACT(c.price_snapshot,'$.model')) AS model,
 JSON_UNQUOTE(JSON_EXTRACT(c.price_snapshot,'$.retail')) AS retail_points
 FROM ai_task t JOIN image_task it ON it.tenant_id=t.tenant_id AND it.user_id=t.user_id AND it.task_id=t.id
 JOIN consumption_log c ON c.tenant_id=t.tenant_id AND c.task_id=t.id
 WHERE t.tenant_id=? AND t.user_id=? AND t.id=? ORDER BY c.id LIMIT 1 FOR UPDATE`, tenantID, userID, taskID).Scan(&result).Error
	if err != nil {
		return Submission{}, err
	}
	if result.TaskNo == "" {
		return Submission{}, gorm.ErrRecordNotFound
	}
	// user_reserved is already the total reserve for the submission.
	return result, nil
}

func newID(prefix string) string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	}
	return prefix + "_" + hex.EncodeToString(b[:])
}

func parsePoints(value string) *big.Rat {
	r := new(big.Rat)
	if _, ok := r.SetString(value); !ok {
		return new(big.Rat)
	}
	return r
}

func comparePoints(a, b string) int { return parsePoints(a).Cmp(parsePoints(b)) }

func subtractPoints(a, b string) string {
	return parsePoints(a).Sub(parsePoints(a), parsePoints(b)).FloatString(0)
}

func negatePoints(a string) string {
	v := parsePoints(a).Neg(parsePoints(a)).FloatString(0)
	if v == "-0" {
		return "0"
	}
	return v
}

func addPoints(a, b string) string {
	return parsePoints(a).Add(parsePoints(a), parsePoints(b)).FloatString(0)
}

func equalBytes(a, b []byte) bool { return len(a) == len(b) && string(a) == string(b) }

func multiplyPoints(value string, count int) string {
	return new(big.Rat).Mul(parsePoints(value), big.NewRat(int64(count), 1)).FloatString(0)
}

func formatPoints(value float64) string {
	return new(big.Rat).SetFloat64(value).FloatString(0)
}

func nullableAPIKey(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}
