package updater

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	backendRepo  = "ghcr.io/rodert/agiadmin-saas-backend"
	frontendRepo = "ghcr.io/rodert/agiadmin-saas-frontend"
	keepVersions = 3
)

// Phases of the update state machine, shown verbatim in the admin UI.
const (
	PhaseIdle        = "idle"
	PhaseChecking    = "checking"
	PhasePulling     = "pulling"
	PhasePulled      = "pulled" // waiting for 立即更新并重启
	PhaseCountdown   = "countdown"
	PhaseBackingUp   = "backing_up"
	PhaseMigrating   = "migrating"
	PhaseRecreating  = "recreating"
	PhaseHealthCheck = "health_check"
	PhaseRollingBack = "rolling_back"
	PhaseDone        = "done"
	PhaseFailed      = "failed"
)

type Status struct {
	Channel         string         `json:"channel"`
	CurrentVersion  string         `json:"current_version"`
	LatestVersion   string         `json:"latest_version,omitempty"`
	UpdateAvailable bool           `json:"update_available"`
	Phase           string         `json:"phase"`
	Message         string         `json:"message,omitempty"`
	Countdown       int            `json:"countdown,omitempty"`
	TargetVersion   string         `json:"target_version,omitempty"`
	History         []HistoryEntry `json:"history"`
	LastBackup      string         `json:"last_backup,omitempty"`
	UpdatedAt       string         `json:"updated_at,omitempty"`
}

type persisted struct {
	CurrentVersion string         `json:"current_version"`
	History        []HistoryEntry `json:"history"`
	LastBackup     string         `json:"last_backup,omitempty"`
}

type Service struct {
	docker  *dockerClient
	token   string
	channel string
	dataDir string
	log     *slog.Logger
	client  *http.Client

	mu       sync.Mutex
	status   Status
	cancel   context.CancelFunc // cancels countdown
	rollback bool               // current apply is a rollback
}

func NewFromEnv(log *slog.Logger) *Service {
	channel := strings.ToLower(os.Getenv("UPDATE_CHANNEL"))
	if channel != "test" && channel != "stable" {
		if os.Getenv("APP_VERSION") == "test" {
			channel = "test"
		} else {
			channel = "stable"
		}
	}
	dataDir := os.Getenv("UPDATER_DATA_DIR")
	if dataDir == "" {
		dataDir = "/backups"
	}
	s := &Service{
		docker:  newDockerClient(envOr("DOCKER_SOCKET", "/var/run/docker.sock")),
		token:   os.Getenv("UPDATER_TOKEN"),
		channel: channel,
		dataDir: dataDir,
		log:     log,
		client:  &http.Client{Timeout: 30 * time.Second},
	}
	s.status = Status{Channel: channel, Phase: PhaseIdle, CurrentVersion: s.currentVersion(), History: []HistoryEntry{}}
	s.loadPersisted()
	return s
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func (s *Service) currentVersion() string {
	if v := os.Getenv("APP_VERSION"); v != "" {
		return v
	}
	if s.channel == "test" {
		return "test"
	}
	return "latest"
}

func (s *Service) statePath() string { return filepath.Join(s.dataDir, "updater-state.json") }

func (s *Service) loadPersisted() {
	raw, err := os.ReadFile(s.statePath())
	if err != nil {
		return
	}
	var p persisted
	if json.Unmarshal(raw, &p) == nil {
		if p.History != nil {
			s.status.History = p.History
		}
		s.status.LastBackup = p.LastBackup
		if p.CurrentVersion != "" && os.Getenv("APP_VERSION") == "" {
			s.status.CurrentVersion = p.CurrentVersion
		}
	}
}

func (s *Service) savePersisted() {
	_ = os.MkdirAll(s.dataDir, 0o755)
	raw, _ := json.MarshalIndent(persisted{
		CurrentVersion: s.status.CurrentVersion,
		History:        s.status.History,
		LastBackup:     s.status.LastBackup,
	}, "", "  ")
	tmp := s.statePath() + ".tmp"
	if os.WriteFile(tmp, raw, 0o644) == nil {
		_ = os.Rename(tmp, s.statePath())
	}
}

func (s *Service) setPhase(phase, message string) {
	s.mu.Lock()
	s.status.Phase = phase
	s.status.Message = message
	s.status.UpdatedAt = time.Now().Format(time.RFC3339)
	s.mu.Unlock()
	s.log.Info("updater_phase", "phase", phase, "message", message)
}

func (s *Service) snapshot() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.status
	if out.History == nil {
		out.History = []HistoryEntry{}
	}
	return out
}

func (s *Service) busy() bool {
	switch s.snapshot().Phase {
	case PhaseChecking, PhasePulling, PhaseCountdown, PhaseBackingUp,
		PhaseMigrating, PhaseRecreating, PhaseHealthCheck, PhaseRollingBack:
		return true
	}
	return false
}

// ---- GHCR version check (anonymous, public packages) ----

func (s *Service) ghcrToken(ctx context.Context, repo string) (string, error) {
	name := strings.TrimPrefix(repo, "ghcr.io/")
	url := "https://ghcr.io/token?service=ghcr.io&scope=repository:" + name + ":pull"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil || out.Token == "" {
		return "", fmt.Errorf("获取 GHCR 匿名令牌失败")
	}
	return out.Token, nil
}

func (s *Service) ghcrTags(ctx context.Context, repo string) ([]string, error) {
	token, err := s.ghcrToken(ctx, repo)
	if err != nil {
		return nil, err
	}
	name := strings.TrimPrefix(repo, "ghcr.io/")
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://ghcr.io/v2/"+name+"/tags/list?n=200", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out struct {
		Tags []string `json:"tags"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, err
	}
	return out.Tags, nil
}

func (s *Service) ghcrDigest(ctx context.Context, repo, tag string) (string, error) {
	token, err := s.ghcrToken(ctx, repo)
	if err != nil {
		return "", err
	}
	name := strings.TrimPrefix(repo, "ghcr.io/")
	req, _ := http.NewRequestWithContext(ctx, http.MethodHead, "https://ghcr.io/v2/"+name+"/manifests/"+tag, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.manifest.v1+json")
	resp, err := s.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("查询 %s:%s 摘要失败: %s", repo, tag, resp.Status)
	}
	return resp.Header.Get("Docker-Content-Digest"), nil
}

// check resolves the newest version on the configured channel.
// stable: highest vX.Y.Z tag; test: digest of the rolling test tag.
func (s *Service) check(ctx context.Context) {
	s.setPhase(PhaseChecking, "正在检测新版本…")
	latest, available, message, err := s.resolveLatest(ctx)
	s.mu.Lock()
	if err != nil {
		s.status.Phase = PhaseFailed
		s.status.Message = "检测更新失败：" + err.Error()
	} else {
		s.status.Phase = PhaseIdle
		s.status.LatestVersion = latest
		s.status.UpdateAvailable = available
		s.status.Message = message
	}
	s.status.UpdatedAt = time.Now().Format(time.RFC3339)
	s.mu.Unlock()
}

func (s *Service) resolveLatest(ctx context.Context) (latest string, available bool, message string, err error) {
	current := s.snapshot().CurrentVersion
	if s.channel == "test" {
		digest, err := s.ghcrDigest(ctx, backendRepo, "test")
		if err != nil {
			return "", false, "", err
		}
		short := strings.TrimPrefix(digest, "sha256:")
		if len(short) > 12 {
			short = short[:12]
		}
		latest = "test-" + short
		// Compare against the running api image digest when possible.
		_, services, derr := s.docker.projectContainers(ctx)
		if derr == nil {
			if api, ierr := s.docker.inspectContainer(ctx, services["api"]); ierr == nil {
				if img, ierr := s.docker.inspectImage(ctx, api.Image); ierr == nil {
					for _, rd := range img.RepoDigests {
						if strings.HasSuffix(rd, "@"+digest) {
							return latest, false, "已是最新 test 镜像", nil
						}
					}
				}
			}
		}
		if current == latest {
			return latest, false, "已是最新 test 镜像", nil
		}
		return latest, true, "发现新的 test 镜像", nil
	}
	tags, err := s.ghcrTags(ctx, backendRepo)
	if err != nil {
		return "", false, "", err
	}
	latest = LatestSemverTag(tags)
	if latest == "" {
		return "", false, "尚未发布正式版本（无 vX.Y.Z 标签）", nil
	}
	if CompareSemver(latest, current) > 0 {
		return latest, true, "发现新版本 " + latest, nil
	}
	return latest, false, "已是最新版本", nil
}

func (s *Service) targetRefs(version string) (backend, frontend string) {
	if s.channel == "test" && !strings.HasPrefix(version, "rollback") {
		return backendRepo + ":test", frontendRepo + ":test"
	}
	return backendRepo + ":" + version, frontendRepo + ":" + version
}

// pull downloads the target images; on success the UI shows
// 「立即更新并重启」.
func (s *Service) pull(ctx context.Context, version string) {
	s.setPhase(PhasePulling, "正在拉取镜像…")
	backend, frontend := s.targetRefs(version)
	for _, ref := range []string{backend, frontend} {
		if err := s.docker.pullImage(ctx, ref, func(msg string) { s.setPhase(PhasePulling, msg) }); err != nil {
			s.setPhase(PhaseFailed, err.Error())
			return
		}
	}
	s.mu.Lock()
	s.status.TargetVersion = version
	s.mu.Unlock()
	s.setPhase(PhasePulled, "镜像拉取完成，可以立即更新并重启")
}

// apply runs countdown -> backup -> migrate -> recreate -> health
// check, auto-rolling back to the previous images on failure.
// For rollback, backend/frontend refs point at local rollback tags.
func (s *Service) apply(ctx context.Context, version, backendRef, frontendRef string, isRollback bool) {
	s.mu.Lock()
	s.status.TargetVersion = version
	s.rollback = isRollback
	countdownCtx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.mu.Unlock()
	defer cancel()

	s.setPhase(PhaseCountdown, "5 秒后开始更新，可取消")
	for i := 5; i > 0; i-- {
		s.mu.Lock()
		s.status.Countdown = i
		s.mu.Unlock()
		select {
		case <-countdownCtx.Done():
			s.mu.Lock()
			s.status.Countdown = 0
			s.mu.Unlock()
			s.setPhase(PhasePulled, "已取消更新，镜像已拉取，可再次点击立即更新并重启")
			if isRollback {
				s.setPhase(PhaseIdle, "已取消回退")
			}
			return
		case <-time.After(time.Second):
		}
	}
	s.mu.Lock()
	s.status.Countdown = 0
	s.mu.Unlock()

	if err := s.doApply(ctx, version, backendRef, frontendRef, isRollback); err != nil {
		s.setPhase(PhaseFailed, err.Error())
		return
	}
	s.setPhase(PhaseDone, "更新完成，当前版本 "+version)
}

func (s *Service) doApply(ctx context.Context, version, backendRef, frontendRef string, isRollback bool) error {
	_, services, err := s.docker.projectContainers(ctx)
	if err != nil {
		return err
	}
	for _, svc := range []string{"api", "worker", "frontend", "mysql"} {
		if services[svc] == "" {
			return fmt.Errorf("找不到 %s 容器", svc)
		}
	}
	previous := s.snapshot().CurrentVersion

	// 1. Backup first; abort the whole update when it fails.
	s.setPhase(PhaseBackingUp, "正在备份数据库…")
	backupFile, err := s.backupDatabase(ctx, services["mysql"])
	if err != nil {
		return fmt.Errorf("数据库备份失败，已中止更新：%w", err)
	}
	s.mu.Lock()
	s.status.LastBackup = backupFile
	s.mu.Unlock()
	s.savePersisted()

	// 2. Keep the previous images under rollback tags (last 3 versions).
	if !isRollback && previous != "" && previous != version {
		if err := s.retainPrevious(ctx, services, previous, backupFile); err != nil {
			s.log.Error("updater_retain_failed", "error", err)
		}
	}

	// 3. Migrate + seed with the new backend image before switching.
	s.setPhase(PhaseMigrating, "正在执行数据库迁移…")
	apiOld, err := s.docker.inspectContainer(ctx, services["api"])
	if err != nil {
		return err
	}
	for _, cmd := range [][]string{{"migrate"}, {"seed-demo"}} {
		if logs, err := s.docker.runOneOff(ctx, apiOld, backendRef, cmd); err != nil {
			return fmt.Errorf("迁移失败，已中止更新（旧版本继续运行）：%w\n%s", err, tail(logs, 800))
		}
	}

	// 4. Recreate api/worker/frontend; keep old containers until the
	// health check passes so we can switch straight back.
	s.setPhase(PhaseRecreating, "正在重建容器…")
	type swapped struct {
		service, oldID, oldName, newID string
	}
	var done []swapped
	rollbackAll := func(reason error) error {
		s.setPhase(PhaseRollingBack, "更新失败，正在自动回退到 "+previous+"…")
		for i := len(done) - 1; i >= 0; i-- {
			sw := done[i]
			_ = s.docker.stopContainer(ctx, sw.newID, 10)
			_ = s.docker.removeContainer(ctx, sw.newID)
			_ = s.docker.renameContainer(ctx, sw.oldID, sw.oldName)
			_ = s.docker.startContainer(ctx, sw.oldID)
		}
		return fmt.Errorf("更新失败，已自动回退到 %s：%w", previous, reason)
	}
	plan := []struct{ service, image string }{
		{"api", backendRef}, {"worker", backendRef}, {"frontend", frontendRef},
	}
	for _, step := range plan {
		old, err := s.docker.inspectContainer(ctx, services[step.service])
		if err != nil {
			return rollbackAll(err)
		}
		name := strings.TrimPrefix(old.Name, "/")
		parked := fmt.Sprintf("%s-old-%d", name, time.Now().Unix())
		if err := s.docker.stopContainer(ctx, old.ID, 15); err != nil {
			return rollbackAll(err)
		}
		if err := s.docker.renameContainer(ctx, old.ID, parked); err != nil {
			_ = s.docker.startContainer(ctx, old.ID)
			return rollbackAll(err)
		}
		newID, err := s.docker.createLike(ctx, old, name, step.image, map[string]string{"APP_VERSION": version})
		if err != nil {
			_ = s.docker.renameContainer(ctx, old.ID, name)
			_ = s.docker.startContainer(ctx, old.ID)
			return rollbackAll(err)
		}
		done = append(done, swapped{step.service, old.ID, name, newID})
		if err := s.docker.startContainer(ctx, newID); err != nil {
			return rollbackAll(err)
		}
	}

	// 5. Health check the new stack through compose DNS names.
	s.setPhase(PhaseHealthCheck, "正在健康检查…")
	if err := s.healthCheck(ctx); err != nil {
		return rollbackAll(err)
	}

	// Success: drop parked old containers, record version, prune.
	for _, sw := range done {
		_ = s.docker.removeContainer(ctx, sw.oldID)
	}
	s.mu.Lock()
	s.status.CurrentVersion = version
	s.status.UpdateAvailable = false
	s.status.TargetVersion = ""
	s.mu.Unlock()
	s.savePersisted()
	s.pruneOldImages(ctx)
	return nil
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

func (s *Service) backupDatabase(ctx context.Context, mysqlID string) (string, error) {
	if err := os.MkdirAll(s.dataDir, 0o755); err != nil {
		return "", err
	}
	name := "backup-" + time.Now().Format("20060102-150405") + ".sql"
	path := filepath.Join(s.dataDir, name)
	file, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	cmd := []string{"sh", "-c", `mysqldump -uroot -p"$MYSQL_ROOT_PASSWORD" --single-transaction --routines --triggers "$MYSQL_DATABASE"`}
	code, err := s.docker.execToFile(ctx, mysqlID, cmd, file)
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", fmt.Errorf("mysqldump 退出码 %d", code)
	}
	if info, err := file.Stat(); err != nil || info.Size() == 0 {
		return "", fmt.Errorf("备份文件为空")
	}
	return name, nil
}

func (s *Service) retainPrevious(ctx context.Context, services map[string]string, previous, backupFile string) error {
	api, err := s.docker.inspectContainer(ctx, services["api"])
	if err != nil {
		return err
	}
	frontend, err := s.docker.inspectContainer(ctx, services["frontend"])
	if err != nil {
		return err
	}
	backendTag := RollbackTag(backendRepo, previous)
	frontendTag := RollbackTag(frontendRepo, previous)
	if err := s.docker.tagImage(ctx, api.Image, backendTag); err != nil {
		return err
	}
	if err := s.docker.tagImage(ctx, frontend.Image, frontendTag); err != nil {
		return err
	}
	s.mu.Lock()
	history := append([]HistoryEntry{{
		Version: previous, BackendTag: backendTag, FrontendTag: frontendTag,
		RecordedAt: time.Now().Format(time.RFC3339), BackupFile: backupFile,
	}}, s.status.History...)
	kept, _ := PruneHistory(history, keepVersions)
	s.status.History = kept
	s.mu.Unlock()
	s.savePersisted()
	return nil
}

func (s *Service) pruneOldImages(ctx context.Context) {
	s.mu.Lock()
	_, dropped := PruneHistory(s.status.History, keepVersions)
	s.mu.Unlock()
	for _, e := range dropped {
		_ = s.docker.removeImage(ctx, e.BackendTag)
		_ = s.docker.removeImage(ctx, e.FrontendTag)
	}
	// Also drop rollback tags recorded earlier but already pruned from
	// history by retainPrevious: list local images is out of scope;
	// history is the source of truth and is capped at keepVersions.
}

func (s *Service) healthCheck(ctx context.Context) error {
	deadline := time.Now().Add(2 * time.Minute)
	client := &http.Client{Timeout: 5 * time.Second}
	targets := []string{"http://api:8080/health/ready", "http://frontend:5173/"}
	for _, target := range targets {
		for {
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
			resp, err := client.Do(req)
			if err == nil {
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					break
				}
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("健康检查超时：%s 未就绪", target)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(2 * time.Second):
			}
		}
	}
	return nil
}

// ---- HTTP API (internal only, token authenticated) ----

func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.snapshot())
	})
	mux.HandleFunc("POST /check", func(w http.ResponseWriter, r *http.Request) {
		if s.busy() {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "updater_busy"})
			return
		}
		go s.check(context.Background())
		writeJSON(w, http.StatusAccepted, s.snapshot())
	})
	mux.HandleFunc("POST /pull", func(w http.ResponseWriter, r *http.Request) {
		if s.busy() {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "updater_busy"})
			return
		}
		version := s.snapshot().LatestVersion
		if version == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "先检测更新"})
			return
		}
		go s.pull(context.Background(), version)
		writeJSON(w, http.StatusAccepted, s.snapshot())
	})
	mux.HandleFunc("POST /apply", func(w http.ResponseWriter, r *http.Request) {
		st := s.snapshot()
		if st.Phase != PhasePulled || st.TargetVersion == "" {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "镜像尚未拉取完成"})
			return
		}
		backend, frontend := s.targetRefs(st.TargetVersion)
		go s.apply(context.Background(), st.TargetVersion, backend, frontend, false)
		writeJSON(w, http.StatusAccepted, s.snapshot())
	})
	mux.HandleFunc("POST /rollback", func(w http.ResponseWriter, r *http.Request) {
		if s.busy() {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "updater_busy"})
			return
		}
		var body struct {
			Version string `json:"version"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body)
		for _, e := range s.snapshot().History {
			if e.Version == body.Version {
				go s.apply(context.Background(), e.Version, e.BackendTag, e.FrontendTag, true)
				writeJSON(w, http.StatusAccepted, s.snapshot())
				return
			}
		}
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "该版本不在保留列表中"})
	})
	mux.HandleFunc("POST /cancel", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		cancel := s.cancel
		s.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		writeJSON(w, http.StatusOK, s.snapshot())
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Updater-Token")), []byte(s.token)) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// Run serves the updater HTTP API until ctx is cancelled.
func Run(ctx context.Context, log *slog.Logger) error {
	s := NewFromEnv(log)
	addr := envOr("UPDATER_ADDR", "0.0.0.0:8090")
	server := &http.Server{Addr: addr, Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second}
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	log.Info("updater_listening", "addr", addr, "channel", s.channel, "version", s.snapshot().CurrentVersion)
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}
