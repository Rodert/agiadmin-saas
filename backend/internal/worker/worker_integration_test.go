//go:build integration

package worker

import (
	"agiadmin/backend/internal/app"
	"agiadmin/backend/internal/config"
	"agiadmin/backend/internal/database"
	"agiadmin/backend/internal/identity"
	"agiadmin/backend/internal/modelhub"
	"agiadmin/backend/internal/objectstorage"
	"agiadmin/backend/internal/provider"
	"agiadmin/backend/internal/task"
	"agiadmin/backend/internal/tenant"
	"agiadmin/backend/internal/tenantstorage"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

type recordingProvider struct {
	kind     string
	requests []provider.Request
}

func (p *recordingProvider) Type() string { return p.kind }
func (p *recordingProvider) Generate(ctx context.Context, req provider.Request) (provider.Result, error) {
	p.requests = append(p.requests, req)
	return provider.NewDemoProvider().Generate(ctx, req)
}

func TestDemoWorkerSettlesTaskAndStoresResult(t *testing.T) {
	ctx := context.Background()
	dbConfig, err := config.IntegrationDatabase()
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.Connect(ctx, dbConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	db, err := database.ORM(pool, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	tag := strconv.FormatInt(time.Now().UnixNano(), 36)
	site, err := tenant.Create(ctx, db, "worker-"+tag, "Worker test", "owner", "integration-owner")
	if err != nil {
		t.Fatal(err)
	}
	if err := app.EnableImage(ctx, db, site.SN); err != nil {
		t.Fatal(err)
	}
	channel := db.Exec(`INSERT INTO channel (code,provider_type,endpoint,secret_ref)
 VALUES (?,'demo','demo://local','')`, "worker-"+tag)
	if channel.Error != nil {
		t.Fatal(channel.Error)
	}
	var channelRow struct{ ID int64 }
	if err := db.Table("channel").Select("id").Where("code=?", "worker-"+tag).Take(&channelRow).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO model_price (app_code,public_model,billing_mode,default_supply,default_retail,max_quantity)
 VALUES ('image','demo-model','per_image',3,5,1)
 ON DUPLICATE KEY UPDATE billing_mode='per_image',default_supply=3,default_retail=5,max_quantity=1`).Error; err != nil {
		t.Fatal(err)
	}
	var specID int64
	if err := db.Exec(`INSERT INTO channel_spec
 (channel_id,app_code,spec_code,public_model,upstream_model)
 VALUES (?,'image','test','demo-model','demo-model')`, channelRow.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Table("channel_spec").Select("id").Where("channel_id=? AND spec_code='test'", channelRow.ID).Scan(&specID).Error; err != nil {
		t.Fatal(err)
	}
	// Generated assets upload to the tenant bucket: stand up a fake
	// S3 endpoint and configure the tenant against it.
	objects := map[string][]byte{}
	storageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			data, _ := io.ReadAll(r.Body)
			objects[r.URL.Path] = data
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer storageServer.Close()
	tokenKey := []byte("integration-token-key-0123456789ab")
	if err := tenantstorage.Save(ctx, db, site.ID, tenantstorageConfig(storageServer.URL), 0, 30, tokenKey); err != nil {
		t.Fatal(err)
	}
	user, err := identity.Register(ctx, db, site.ID, "buyer@test.com", "integration-pass")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE tenant SET available_points=10 WHERE id=?", site.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE user SET available_points=10 WHERE tenant_id=? AND id=?", site.ID, user.ID).Error; err != nil {
		t.Fatal(err)
	}
	submission, err := task.SubmitImage(ctx, db, task.SubmitImageInput{
		TenantID: site.ID, UserID: user.ID, IdempotencyKey: "worker-" + tag,
		Prompt: "demo image", Params: []byte(`{"size":"small"}`), SpecID: specID, RequestedCount: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`UPDATE ai_task_job SET priority=2000000000
 WHERE task_id=(SELECT id FROM ai_task WHERE task_no=?)`, submission.TaskNo).Error; err != nil {
		t.Fatal(err)
	}
	// Edit the catalogue after acceptance. Only subsequently submitted tasks use it.
	if _, err := modelhub.SaveSpec(ctx, db, channelRow.ID, specID, modelhub.SpecInput{SpecCode: "test", AppCode: "image", Model: "next-model", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	if _, err := modelhub.SaveChannel(ctx, db, channelRow.ID, modelhub.ChannelInput{Code: "worker-" + tag, ProviderType: "openai", Endpoint: "demo://next", SecretRef: "next-key", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	oldProvider := &recordingProvider{kind: "demo"}
	nextProvider := &recordingProvider{kind: "openai"}
	runner := Runner{DB: db, Providers: provider.NewRegistry(oldProvider, nextProvider), Log: slog.New(slog.NewTextHandler(io.Discard, nil)), TokenKey: tokenKey}
	processed, err := runner.ProcessOnce(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !processed {
		t.Fatal("worker did not claim the submitted task")
	}
	detail, err := task.DetailByNo(ctx, db, site.ID, user.ID, submission.TaskNo)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Status != "success" || detail.BillingStatus != "settled" || len(detail.Results) != 1 || detail.Results[0].TransferStatus != "done" {
		t.Fatalf("unexpected completed task: %+v", detail)
	}
	if !strings.HasPrefix(detail.Results[0].ObjectKey, "tenant-") || !strings.Contains(detail.Results[0].ObjectKey, "/task-") ||
		!strings.HasPrefix(detail.Results[0].URL, storageServer.URL+"/images/tenant-") {
		t.Fatalf("asset not stored in tenant bucket: %+v", detail.Results[0])
	}
	if len(objects) != 1 {
		t.Fatalf("expected one uploaded object, got %v", objects)
	}
	var usedBytes int64
	if err := db.Table("tenant_storage_config").Select("used_bytes").Where("tenant_id=?", site.ID).Scan(&usedBytes).Error; err != nil {
		t.Fatal(err)
	}
	if usedBytes <= 0 {
		t.Fatalf("used_bytes not accumulated: %d", usedBytes)
	}
	var available, frozen string
	if err := db.Table("tenant").Select("available_points AS available,frozen_points AS frozen").Where("id=?", site.ID).Row().Scan(&available, &frozen); err != nil {
		t.Fatal(err)
	}
	if available != "7" || frozen != "0" {
		t.Fatalf("unexpected tenant balance after settlement: %s/%s", available, frozen)
	}
	if err := db.Table("user").Select("available_points AS available,frozen_points AS frozen").Where("tenant_id=? AND id=?", site.ID, user.ID).Row().Scan(&available, &frozen); err != nil {
		t.Fatal(err)
	}
	if available != "5" || frozen != "0" {
		t.Fatalf("unexpected user balance after settlement: %s/%s", available, frozen)
	}
	if len(oldProvider.requests) != 1 || oldProvider.requests[0].Model != "demo-model" || oldProvider.requests[0].Endpoint != "demo://local" || oldProvider.requests[0].SecretRef != "" {
		t.Fatalf("old job did not use the accepted channel and model: %+v", oldProvider.requests)
	}
	next, err := task.SubmitImage(ctx, db, task.SubmitImageInput{TenantID: site.ID, UserID: user.ID, IdempotencyKey: "next-" + tag, Prompt: "next request", SpecID: specID, RequestedCount: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE ai_task_job SET priority=2000000000 WHERE task_id=(SELECT id FROM ai_task WHERE task_no=?)", next.TaskNo).Error; err != nil {
		t.Fatal(err)
	}
	processed, err = runner.ProcessOnce(ctx)
	if err != nil || !processed {
		t.Fatalf("next job processed=%v err=%v", processed, err)
	}
	if len(nextProvider.requests) != 1 || nextProvider.requests[0].Model != "next-model" || nextProvider.requests[0].Endpoint != "demo://next" || nextProvider.requests[0].SecretRef != "next-key" {
		t.Fatalf("new job used unexpected configuration: %+v", nextProvider.requests)
	}
	nextDetail, err := task.DetailByNo(ctx, db, site.ID, user.ID, next.TaskNo)
	if err != nil || nextDetail.ActualPoints != "4" || detail.ActualPoints != "5" {
		t.Fatalf("old/new prices: %v/%v err=%v", detail.ActualPoints, nextDetail.ActualPoints, err)
	}
}

func tenantstorageConfig(endpoint string) objectstorage.Config {
	return objectstorage.Config{
		Provider: objectstorage.ProviderS3, Endpoint: endpoint, Bucket: "images",
		AccessKeyID: "ak", SecretAccessKey: "sk", PathStyle: true,
	}
}
