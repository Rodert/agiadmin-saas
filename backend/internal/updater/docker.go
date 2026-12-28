package updater

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// dockerClient talks to the Docker Engine API over the unix socket.
// No docker CLI is needed inside the image.
type dockerClient struct {
	http *http.Client
}

func newDockerClient(socket string) *dockerClient {
	return &dockerClient{http: &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", socket)
			},
		},
	}}
}

func (c *dockerClient) do(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("docker api %s %s: %w", method, path, err)
	}
	return resp, nil
}

func (c *dockerClient) call(ctx context.Context, method, path string, body, out any) error {
	resp, err := c.do(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("docker api %s %s: %s: %s", method, path, resp.Status, strings.TrimSpace(string(raw)))
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

type containerSummary struct {
	ID     string            `json:"Id"`
	Names  []string          `json:"Names"`
	Image  string            `json:"Image"`
	Labels map[string]string `json:"Labels"`
	State  string            `json:"State"`
}

type containerInspect struct {
	ID     string `json:"Id"`
	Name   string `json:"Name"`
	Image  string `json:"Image"` // image ID
	Config struct {
		Image        string              `json:"Image"`
		Env          []string            `json:"Env"`
		Cmd          []string            `json:"Cmd"`
		Labels       map[string]string   `json:"Labels"`
		ExposedPorts map[string]struct{} `json:"ExposedPorts"`
		User         string              `json:"User"`
	} `json:"Config"`
	HostConfig struct {
		PortBindings  map[string][]map[string]string `json:"PortBindings"`
		RestartPolicy map[string]any                 `json:"RestartPolicy"`
		Binds         []string                       `json:"Binds"`
		NetworkMode   string                         `json:"NetworkMode"`
	} `json:"HostConfig"`
	NetworkSettings struct {
		Networks map[string]struct {
			Aliases []string `json:"Aliases"`
		} `json:"Networks"`
	} `json:"NetworkSettings"`
	State struct {
		Running  bool `json:"Running"`
		ExitCode int  `json:"ExitCode"`
	} `json:"State"`
}

type imageInspect struct {
	ID          string   `json:"Id"`
	RepoTags    []string `json:"RepoTags"`
	RepoDigests []string `json:"RepoDigests"`
}

// projectContainers returns compose project -> service -> container ID
// for every container of this deployment, found via compose labels.
func (c *dockerClient) projectContainers(ctx context.Context) (project string, services map[string]string, err error) {
	var list []containerSummary
	if err := c.call(ctx, http.MethodGet, "/containers/json?all=1", nil, &list); err != nil {
		return "", nil, err
	}
	services = map[string]string{}
	for _, item := range list {
		svc := item.Labels["com.docker.compose.service"]
		proj := item.Labels["com.docker.compose.project"]
		if svc == "" || proj == "" {
			continue
		}
		// The updater knows its own project from its container labels;
		// until then accept the project that owns an "updater" service.
		if svc == "updater" {
			project = proj
		}
		if project == "" || proj == project {
			services[svc] = item.ID
		}
	}
	if project == "" {
		return "", nil, fmt.Errorf("找不到 updater 容器（缺少 compose 标签），无法定位部署项目")
	}
	// Second pass in case updater appeared after other services.
	for _, item := range list {
		if item.Labels["com.docker.compose.project"] == project {
			services[item.Labels["com.docker.compose.service"]] = item.ID
		}
	}
	return project, services, nil
}

func (c *dockerClient) inspectContainer(ctx context.Context, id string) (*containerInspect, error) {
	var out containerInspect
	if err := c.call(ctx, http.MethodGet, "/containers/"+id+"/json", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *dockerClient) inspectImage(ctx context.Context, ref string) (*imageInspect, error) {
	var out imageInspect
	if err := c.call(ctx, http.MethodGet, "/images/"+url.PathEscape(ref)+"/json", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// pullImage pulls repo:tag, reporting progress lines via progress.
func (c *dockerClient) pullImage(ctx context.Context, ref string, progress func(string)) error {
	repo, tag := splitRef(ref)
	path := "/images/create?fromImage=" + url.QueryEscape(repo) + "&tag=" + url.QueryEscape(tag)
	resp, err := c.do(ctx, http.MethodPost, path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return fmt.Errorf("拉取镜像 %s 失败: %s %s", ref, resp.Status, strings.TrimSpace(string(raw)))
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	layers := map[string]string{}
	for scanner.Scan() {
		var line struct {
			Status   string `json:"status"`
			ID       string `json:"id"`
			Progress string `json:"progress"`
			Error    string `json:"error"`
		}
		if json.Unmarshal(scanner.Bytes(), &line) != nil {
			continue
		}
		if line.Error != "" {
			return fmt.Errorf("拉取镜像 %s 失败: %s", ref, line.Error)
		}
		if line.ID != "" {
			layers[line.ID] = line.Status
		}
		if progress != nil {
			done := 0
			for _, s := range layers {
				if strings.Contains(s, "complete") || strings.Contains(s, "exists") {
					done++
				}
			}
			progress(fmt.Sprintf("拉取 %s：%d/%d 层完成", ref, done, len(layers)))
		}
	}
	return scanner.Err()
}

func splitRef(ref string) (repo, tag string) {
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		return ref[:i], ref[i+1:]
	}
	return ref, "latest"
}

func (c *dockerClient) tagImage(ctx context.Context, source, target string) error {
	repo, tag := splitRef(target)
	path := "/images/" + url.PathEscape(source) + "/tag?repo=" + url.QueryEscape(repo) + "&tag=" + url.QueryEscape(tag)
	return c.call(ctx, http.MethodPost, path, nil, nil)
}

func (c *dockerClient) removeImage(ctx context.Context, ref string) error {
	return c.call(ctx, http.MethodDelete, "/images/"+url.PathEscape(ref)+"?force=0&noprune=0", nil, nil)
}

func (c *dockerClient) stopContainer(ctx context.Context, id string, timeoutSec int) error {
	err := c.call(ctx, http.MethodPost, fmt.Sprintf("/containers/%s/stop?t=%d", id, timeoutSec), nil, nil)
	if err != nil && strings.Contains(err.Error(), "304") {
		return nil
	}
	return err
}

func (c *dockerClient) startContainer(ctx context.Context, id string) error {
	err := c.call(ctx, http.MethodPost, "/containers/"+id+"/start", nil, nil)
	if err != nil && strings.Contains(err.Error(), "304") {
		return nil
	}
	return err
}

func (c *dockerClient) renameContainer(ctx context.Context, id, name string) error {
	return c.call(ctx, http.MethodPost, "/containers/"+id+"/rename?name="+url.QueryEscape(name), nil, nil)
}

func (c *dockerClient) removeContainer(ctx context.Context, id string) error {
	return c.call(ctx, http.MethodDelete, "/containers/"+id+"?force=1&v=0", nil, nil)
}

func (c *dockerClient) waitContainer(ctx context.Context, id string) (int, error) {
	var out struct {
		StatusCode int `json:"StatusCode"`
	}
	if err := c.call(ctx, http.MethodPost, "/containers/"+id+"/wait", nil, &out); err != nil {
		return -1, err
	}
	return out.StatusCode, nil
}

func (c *dockerClient) containerLogs(ctx context.Context, id string) string {
	resp, err := c.do(ctx, http.MethodGet, "/containers/"+id+"/logs?stdout=1&stderr=1&tail=50", nil)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return demuxString(raw)
}

// createLike creates a replacement for old with a new image, preserving
// env (with overrides), cmd, labels, ports, binds, restart policy and
// network aliases so compose service DNS names keep working.
func (c *dockerClient) createLike(ctx context.Context, old *containerInspect, name, image string, envOverride map[string]string) (string, error) {
	env := []string{}
	seen := map[string]bool{}
	for _, kv := range old.Config.Env {
		key, _, _ := strings.Cut(kv, "=")
		if v, ok := envOverride[key]; ok {
			env = append(env, key+"="+v)
			seen[key] = true
		} else {
			env = append(env, kv)
		}
	}
	for k, v := range envOverride {
		if !seen[k] {
			env = append(env, k+"="+v)
		}
	}
	networks := map[string]any{}
	for netName, ep := range old.NetworkSettings.Networks {
		networks[netName] = map[string]any{"Aliases": ep.Aliases}
	}
	body := map[string]any{
		"Image":        image,
		"Env":          env,
		"Cmd":          old.Config.Cmd,
		"Labels":       old.Config.Labels,
		"ExposedPorts": old.Config.ExposedPorts,
		"HostConfig": map[string]any{
			"PortBindings":  old.HostConfig.PortBindings,
			"RestartPolicy": old.HostConfig.RestartPolicy,
			"Binds":         old.HostConfig.Binds,
		},
		"NetworkingConfig": map[string]any{"EndpointsConfig": networks},
	}
	if old.Config.User != "" {
		body["User"] = old.Config.User
	}
	var out struct {
		ID string `json:"Id"`
	}
	if err := c.call(ctx, http.MethodPost, "/containers/create?name="+url.QueryEscape(name), body, &out); err != nil {
		return "", err
	}
	return out.ID, nil
}

// runOneOff runs image with cmd on the same networks as like, waits for
// exit and returns combined logs.
func (c *dockerClient) runOneOff(ctx context.Context, like *containerInspect, image string, cmd []string) (string, error) {
	networks := map[string]any{}
	for netName := range like.NetworkSettings.Networks {
		networks[netName] = map[string]any{}
	}
	body := map[string]any{
		"Image":            image,
		"Env":              like.Config.Env,
		"Cmd":              cmd,
		"Labels":           map[string]string{"agiadmin.updater.temp": "1"},
		"NetworkingConfig": map[string]any{"EndpointsConfig": networks},
	}
	var out struct {
		ID string `json:"Id"`
	}
	name := fmt.Sprintf("agiadmin-updater-%s-%d", cmd[0], time.Now().UnixNano())
	if err := c.call(ctx, http.MethodPost, "/containers/create?name="+name, body, &out); err != nil {
		return "", err
	}
	defer c.removeContainer(context.Background(), out.ID)
	if err := c.startContainer(ctx, out.ID); err != nil {
		return "", err
	}
	code, err := c.waitContainer(ctx, out.ID)
	logs := c.containerLogs(ctx, out.ID)
	if err != nil {
		return logs, err
	}
	if code != 0 {
		return logs, fmt.Errorf("%s 退出码 %d", strings.Join(cmd, " "), code)
	}
	return logs, nil
}

// execToFile runs cmd inside a container and streams stdout to w,
// returning the exit code. Used for mysqldump inside the mysql image.
func (c *dockerClient) execToFile(ctx context.Context, containerID string, cmd []string, w io.Writer) (int, error) {
	var created struct {
		ID string `json:"Id"`
	}
	body := map[string]any{"AttachStdout": true, "AttachStderr": true, "Cmd": cmd}
	if err := c.call(ctx, http.MethodPost, "/containers/"+containerID+"/exec", body, &created); err != nil {
		return -1, err
	}
	resp, err := c.do(ctx, http.MethodPost, "/exec/"+created.ID+"/start", map[string]any{"Detach": false, "Tty": false})
	if err != nil {
		return -1, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return -1, fmt.Errorf("exec 启动失败: %s %s", resp.Status, strings.TrimSpace(string(raw)))
	}
	if err := demux(resp.Body, w, io.Discard); err != nil {
		return -1, err
	}
	var inspect struct {
		ExitCode int  `json:"ExitCode"`
		Running  bool `json:"Running"`
	}
	if err := c.call(ctx, http.MethodGet, "/exec/"+created.ID+"/json", nil, &inspect); err != nil {
		return -1, err
	}
	return inspect.ExitCode, nil
}

// demux splits Docker's multiplexed stream (8-byte frame headers).
func demux(r io.Reader, stdout, stderr io.Writer) error {
	header := make([]byte, 8)
	for {
		if _, err := io.ReadFull(r, header); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				return nil
			}
			return err
		}
		size := int64(binary.BigEndian.Uint32(header[4:8]))
		target := stdout
		if header[0] == 2 {
			target = stderr
		}
		if _, err := io.CopyN(target, r, size); err != nil {
			return err
		}
	}
}

func demuxString(raw []byte) string {
	var buf bytes.Buffer
	_ = demux(bytes.NewReader(raw), &buf, &buf)
	if buf.Len() == 0 {
		return string(raw)
	}
	return buf.String()
}
