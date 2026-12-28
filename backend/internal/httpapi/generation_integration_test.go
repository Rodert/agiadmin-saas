//go:build integration

package httpapi_test

import (
	"agiadmin/backend/internal/app"
	"agiadmin/backend/internal/config"
	"agiadmin/backend/internal/database"
	"agiadmin/backend/internal/httpapi"
	"agiadmin/backend/internal/identity"
	"agiadmin/backend/internal/task"
	"agiadmin/backend/internal/tenant"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestImageSubmissionReservesBothBalancesAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	dbConfig, err := config.IntegrationDatabase()
	must(t, err)
	pool, err := database.Connect(ctx, dbConfig)
	must(t, err)
	defer pool.Close()
	db, err := database.ORM(pool, io.Discard)
	must(t, err)
	settings, err := config.ServerConfig()
	must(t, err)
	cache := redis.NewClient(&redis.Options{Addr: settings.RedisAddress, Password: settings.RedisPassword})
	defer cache.Close()
	api := httpapi.New(db, pool, cache, settings, slog.New(slog.NewTextHandler(io.Discard, nil)))

	tag := strconv.FormatInt(time.Now().UnixNano(), 36)
	site, err := tenant.Create(ctx, db, "submit-"+tag, "Submit", "owner", "integration-owner")
	must(t, err)
	must(t, app.EnableImage(ctx, db, site.SN))
	insert := func(query string, args ...any) int64 {
		t.Helper()
		result, execErr := pool.Exec(query, args...)
		must(t, execErr)
		id, idErr := result.LastInsertId()
		must(t, idErr)
		return id
	}
	channelID := insert("INSERT INTO channel (code,provider_type,endpoint,secret_ref) VALUES (?,'test','local','test')", "submit-"+tag)
	specID := insert("INSERT INTO channel_spec (channel_id,app_code,spec_code,public_model,upstream_model) VALUES (?,'image','one','test-model','test-model')", channelID)
	insert("INSERT INTO model_price (app_code,public_model,billing_mode,default_supply,default_retail,max_quantity) VALUES ('image','test-model','per_image',3,5,4) ON DUPLICATE KEY UPDATE billing_mode='per_image',default_supply=3,default_retail=5,max_quantity=4")
	// Image submission requires a configured tenant bucket.
	insert("INSERT INTO tenant_storage_config (tenant_id,provider,endpoint,bucket,access_key_id,secret_cipher,public_base_url) VALUES (?,'r2','https://acct.r2.cloudflarestorage.com','images','ak',X'01','https://img.example.com')", site.ID)
	user, err := identity.Register(ctx, db, site.ID, "buyer@test.com", "integration-pass")
	must(t, err)
	_, err = pool.Exec(`INSERT INTO user_membership (tenant_id,user_id,plan_id,source_type,source_no,starts_at)
 SELECT tenant_id,user_id,plan_id,'grant','second-grant',UTC_TIMESTAMP(6)
 FROM user_membership WHERE tenant_id=? AND user_id=?`, site.ID, user.ID)
	must(t, err)
	token, _, err := identity.Login(ctx, db, settings.TokenKey, site.ID, "buyer@test.com", "integration-pass", identity.ClientInfo{IP: "127.0.0.1", UserAgent: "integration-test"})
	must(t, err)
	_, err = pool.Exec("UPDATE tenant SET available_points=20 WHERE id=?", site.ID)
	must(t, err)
	_, err = pool.Exec("UPDATE user SET available_points=30 WHERE tenant_id=? AND id=?", site.ID, user.ID)
	must(t, err)
	host := site.SN + "." + settings.PlatformHost
	call := func(body string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest("POST", "/v1/image-tasks", strings.NewReader(body))
		r.Host = host
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("submission got %d, want %d: %s", w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	body := fmt.Sprintf(`{"idempotency_key":"%s","prompt":"a red fox","params":{"size":"1024x1024"},"spec_id":%d,"requested_count":4}`, "key-"+tag, specID)
	for _, balances := range []struct{ tenant, user int }{{2, 30}, {20, 4}} {
		_, err = pool.Exec("UPDATE tenant SET available_points=? WHERE id=?", balances.tenant, site.ID)
		must(t, err)
		_, err = pool.Exec("UPDATE user SET available_points=? WHERE tenant_id=? AND id=?", balances.user, site.ID, user.ID)
		must(t, err)
		if got := string(call(body, 409)); !strings.Contains(got, "insufficient_points") {
			t.Fatalf("unexpected rejection %s", got)
		}
		var records int
		must(t, pool.QueryRow(`SELECT (SELECT COUNT(*) FROM submission_receipt WHERE tenant_id=?) + (SELECT COUNT(*) FROM ai_task WHERE tenant_id=?) + (SELECT COUNT(*) FROM point_log WHERE tenant_id=?)`, site.ID, site.ID, site.ID).Scan(&records))
		if records != 0 {
			t.Fatalf("rejected submission left %d records", records)
		}
	}
	_, err = pool.Exec("UPDATE tenant SET available_points=20 WHERE id=?", site.ID)
	must(t, err)
	_, err = pool.Exec("UPDATE user SET available_points=30 WHERE tenant_id=? AND id=?", site.ID, user.ID)
	must(t, err)
	var first struct {
		TaskNo  string `json:"task_no"`
		Created bool   `json:"created"`
	}
	must(t, json.Unmarshal(call(body, 202), &first))
	if first.TaskNo == "" || !first.Created {
		t.Fatalf("unexpected first submission: %+v", first)
	}
	detailRequest := httptest.NewRequest("GET", "/v1/tasks/"+first.TaskNo, nil)
	detailRequest.Host = host
	detailRequest.Header.Set("Authorization", "Bearer "+token)
	detailResponse := httptest.NewRecorder()
	api.ServeHTTP(detailResponse, detailRequest)
	if detailResponse.Code != 200 {
		t.Fatalf("task detail got %d: %s", detailResponse.Code, detailResponse.Body.String())
	}
	var detail struct {
		TaskNo         string            `json:"task_no"`
		RequestedCount int               `json:"requested_count"`
		BillingStatus  string            `json:"billing_status"`
		Params         map[string]string `json:"params"`
	}
	must(t, json.Unmarshal(detailResponse.Body.Bytes(), &detail))
	if detail.TaskNo != first.TaskNo || detail.RequestedCount != 4 || detail.BillingStatus != "reserved" || detail.Params["size"] != "1024x1024" {
		t.Fatalf("unexpected task detail: %+v", detail)
	}
	var available, frozen string
	must(t, pool.QueryRow("SELECT available_points,frozen_points FROM tenant WHERE id=?", site.ID).Scan(&available, &frozen))
	if available != "8" || frozen != "12" { // supply 3/image x 4
		t.Fatalf("unexpected tenant balance %s/%s", available, frozen)
	}
	must(t, pool.QueryRow("SELECT available_points,frozen_points FROM user WHERE tenant_id=? AND id=?", site.ID, user.ID).Scan(&available, &frozen))
	if available != "10" || frozen != "20" { // retail 5/image x 4
		t.Fatalf("unexpected user balance %s/%s", available, frozen)
	}
	var tasks, jobs, entries int
	must(t, pool.QueryRow("SELECT COUNT(*) FROM ai_task WHERE tenant_id=? AND user_id=?", site.ID, user.ID).Scan(&tasks))
	must(t, pool.QueryRow("SELECT COUNT(*) FROM ai_task_job WHERE tenant_id=? AND task_id=(SELECT id FROM ai_task WHERE task_no=?)", site.ID, first.TaskNo).Scan(&jobs))
	must(t, pool.QueryRow("SELECT COUNT(*) FROM point_log WHERE tenant_id=? AND consumption_id=(SELECT id FROM consumption_log WHERE task_id=(SELECT id FROM ai_task WHERE task_no=?))", site.ID, first.TaskNo).Scan(&entries))
	if tasks != 1 || jobs != 1 || entries != 2 {
		t.Fatalf("unexpected accepted records tasks=%d jobs=%d ledger=%d", tasks, jobs, entries)
	}
	_, err = pool.Exec(`UPDATE ai_task_job
SET priority=2147483647
WHERE task_id=(SELECT id FROM ai_task WHERE task_no=?)`, first.TaskNo)
	must(t, err)
	_, err = pool.Exec("UPDATE tenant SET available_points=0 WHERE id=?", site.ID)
	must(t, err)
	_, err = pool.Exec("UPDATE user SET available_points=0 WHERE tenant_id=? AND id=?", site.ID, user.ID)
	must(t, err)
	_, err = pool.Exec("UPDATE tenant_app SET granted=0,enabled=0 WHERE tenant_id=? AND app_code='image'", site.ID)
	must(t, err)
	claimed, err := task.Claim(ctx, db)
	must(t, err)
	if claimed.TaskID == 0 || claimed.Status != "running" || claimed.Attempts != 1 || claimed.LeaseToken == "" {
		t.Fatalf("unexpected claimed job: %+v", claimed)
	}
	_, err = pool.Exec("UPDATE ai_task_job SET lease_until=DATE_SUB(UTC_TIMESTAMP(6),INTERVAL 1 SECOND) WHERE id=?", claimed.ID)
	must(t, err)
	if err := task.Complete(ctx, db, claimed.ID, claimed.LeaseToken); err != task.ErrLeaseLost {
		t.Fatalf("expired lease unexpectedly completed the job: %v", err)
	}
	if err := task.Fail(ctx, db, claimed.ID, claimed.LeaseToken, "late failure"); err != task.ErrLeaseLost {
		t.Fatalf("expired lease unexpectedly failed the job: %v", err)
	}
	var replay struct {
		TaskNo  string `json:"task_no"`
		Created bool   `json:"created"`
	}
	must(t, json.Unmarshal(call(body, 202), &replay))
	if replay.TaskNo != first.TaskNo || replay.Created {
		t.Fatalf("unexpected idempotent replay: %+v", replay)
	}
	idPathRequest := httptest.NewRequest("POST", fmt.Sprintf("/t/%d/v1/image-tasks", site.ID), strings.NewReader(body))
	idPathRequest.Host = settings.PlatformHost
	idPathRequest.Header.Set("Authorization", "Bearer "+token)
	idPathRequest.Header.Set("Content-Type", "application/json")
	idPathResponse := httptest.NewRecorder()
	api.ServeHTTP(idPathResponse, idPathRequest)
	if idPathResponse.Code != 202 || idPathResponse.Header().Get("Location") != fmt.Sprintf("/t/%d/v1/tasks/%s", site.ID, first.TaskNo) {
		t.Fatalf("tenant path response got %d and location %q", idPathResponse.Code, idPathResponse.Header().Get("Location"))
	}
	changed := strings.Replace(body, "a red fox", "a blue fox", 1)
	call(changed, 409)
	if err := pool.QueryRow("SELECT COUNT(*) FROM ai_task WHERE tenant_id=? AND user_id=?", site.ID, user.ID).Scan(&tasks); err != nil {
		t.Fatal(err)
	}
	if tasks != 1 {
		t.Fatalf("conflicting replay created another task: %d", tasks)
	}
	_, err = pool.Exec("UPDATE tenant_app SET granted=1,enabled=1 WHERE tenant_id=? AND app_code='image'", site.ID)
	must(t, err)
	_, err = pool.Exec("UPDATE tenant SET available_points=3 WHERE id=?", site.ID)
	must(t, err)
	_, err = pool.Exec("UPDATE user SET available_points=5 WHERE tenant_id=? AND id=?", site.ID, user.ID)
	must(t, err)
	raceBody := fmt.Sprintf(`{"idempotency_key":"race-%s","prompt":"one accepted request","params":{},"spec_id":%d,"requested_count":1}`, tag, specID)
	type concurrentResponse struct {
		status int
		body   []byte
	}
	start := make(chan struct{})
	responses := make(chan concurrentResponse, 2)
	for range 2 {
		go func() {
			<-start
			r := httptest.NewRequest("POST", "/v1/image-tasks", strings.NewReader(raceBody))
			r.Host = host
			r.Header.Set("Authorization", "Bearer "+token)
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			api.ServeHTTP(w, r)
			responses <- concurrentResponse{status: w.Code, body: w.Body.Bytes()}
		}()
	}
	close(start)
	var raceTask string
	createdCount := 0
	for range 2 {
		response := <-responses
		if response.status != 202 {
			t.Fatalf("concurrent duplicate submission got %d: %s", response.status, response.body)
		}
		var submission struct {
			TaskNo  string `json:"task_no"`
			Created bool   `json:"created"`
		}
		must(t, json.Unmarshal(response.body, &submission))
		if raceTask == "" {
			raceTask = submission.TaskNo
		} else if raceTask != submission.TaskNo {
			t.Fatalf("concurrent requests created different tasks: %q and %q", raceTask, submission.TaskNo)
		}
		if submission.Created {
			createdCount++
		}
	}
	if createdCount != 1 {
		t.Fatalf("expected one concurrent acceptance, got %d", createdCount)
	}
	_, err = pool.Exec("UPDATE ai_task_job SET priority=2147483647 WHERE task_id=(SELECT id FROM ai_task WHERE task_no=?)", raceTask)
	must(t, err)
	next, err := task.Claim(ctx, db)
	must(t, err)
	if next.TenantID != site.ID || next.ID == claimed.ID {
		t.Fatalf("expected the second submitted job, got %+v", next)
	}
	must(t, task.Fail(ctx, db, next.ID, next.LeaseToken, "demo failure"))
	var released int
	must(t, pool.QueryRow(`SELECT COUNT(*) FROM ai_task t
 JOIN ai_task_job j ON j.task_id=t.id JOIN consumption_log c ON c.id=j.consumption_id
 WHERE t.task_no IN (?,?) AND j.status='failed' AND t.status='failed' AND c.billing_status='released'`, first.TaskNo, raceTask).Scan(&released))
	// The lease-expired first job is unknown (reservation kept for
	// reconciliation); only the definitely-failed second job releases.
	if released != 1 {
		t.Fatalf("expected only the failed task to release its reservation, got %d", released)
	}
	var unknown int
	must(t, pool.QueryRow(`SELECT COUNT(*) FROM ai_task t
 JOIN ai_task_job j ON j.task_id=t.id
 WHERE t.task_no=? AND j.status='unknown' AND t.status='unknown'`, first.TaskNo).Scan(&unknown))
	if unknown != 1 {
		t.Fatalf("expected lease-expired task to be unknown, got %d", unknown)
	}
}
