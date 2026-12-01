package updater

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// DaemonConfig configures the local container upgrade sidecar daemon.
type DaemonConfig struct {
	SocketPath      string
	IPCDir          string
	AllowedRepo     string
	RegistryToken   string
	ComposeProject  string
	TargetService   string
	TargetContainer string
	AllowLocal      bool
	VerifyTimeout   time.Duration
	PollInterval    time.Duration
	PreStopDelay    time.Duration
	Logger          *slog.Logger
	Now             func() time.Time
}

type dockerDaemon struct {
	cfg        DaemonConfig
	httpClient *http.Client
	apiPrefix  string
	status     DaemonStatus
}

// RunDaemon starts the updater daemon loop until ctx is canceled.
func RunDaemon(ctx context.Context, cfg DaemonConfig) error {
	if cfg.SocketPath == "" {
		cfg.SocketPath = "/var/run/docker.sock"
	}
	if cfg.IPCDir == "" {
		cfg.IPCDir = DefaultIPCDir
	}
	if cfg.AllowedRepo == "" {
		cfg.AllowedRepo = DefaultImageRepo
	}
	_, _, normalizedRepo, err := ParseImageRepo(cfg.AllowedRepo)
	if err != nil {
		return err
	}
	cfg.AllowedRepo = normalizedRepo
	if cfg.TargetService == "" {
		cfg.TargetService = "quietdesk-server"
	}
	if cfg.VerifyTimeout <= 0 {
		cfg.VerifyTimeout = 60 * time.Second
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = time.Second
	}
	if cfg.PreStopDelay <= 0 {
		cfg.PreStopDelay = 600 * time.Millisecond
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.NewJSONHandler(os.Stderr, nil))
	}

	d := &dockerDaemon{
		cfg: cfg,
		httpClient: &http.Client{
			Transport: &http.Transport{
				DisableKeepAlives: true,
				DialContext: func(dialCtx context.Context, _, _ string) (net.Conn, error) {
					return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(dialCtx, "unix", cfg.SocketPath)
				},
			},
		},
		status: DaemonStatus{
			AllowedRepo: normalizedRepo,
			State:       StateIdle,
		},
	}

	if err := d.detectAPIVersion(ctx); err != nil {
		return fmt.Errorf("connect docker socket: %w", err)
	}
	d.recoverInterruptedRollback(ctx)
	d.refreshTargetState(ctx)
	_ = d.writeStatus()

	cfg.Logger.Info("quietdesk updater daemon ready", "allowedRepo", cfg.AllowedRepo, "apiPrefix", d.apiPrefix)

	pollTicker := time.NewTicker(cfg.PollInterval)
	defer pollTicker.Stop()
	heartbeatTicker := time.NewTicker(5 * time.Second)
	defer heartbeatTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-heartbeatTicker.C:
			d.refreshTargetState(ctx)
			_ = d.writeStatus()
		case <-pollTicker.C:
			var req UpgradeRequest
			if err := ReadJSON(cfg.IPCDir, RequestFile, &req); err != nil {
				continue
			}
			_ = os.Remove(filepath.Join(cfg.IPCDir, RequestFile))
			d.executeUpgrade(ctx, req)
		}
	}
}

func (d *dockerDaemon) now() time.Time {
	if d.cfg.Now != nil {
		return d.cfg.Now()
	}
	return time.Now()
}

func (d *dockerDaemon) writeStatus() error {
	d.status.UpdatedAt = d.now().Unix()
	d.status.AllowedRepo = d.cfg.AllowedRepo
	return WriteAtomicJSON(d.cfg.IPCDir, StatusFile, d.status)
}

func (d *dockerDaemon) setState(state, message string) {
	d.status.State = state
	d.status.Message = message
	_ = d.writeStatus()
}

func (d *dockerDaemon) finishUpgrade(result, message string) {
	d.status.State = StateIdle
	d.status.LastResult = result
	d.status.LastFinishedAt = d.now().Unix()
	d.status.Message = message
	_ = d.writeStatus()
}

func (d *dockerDaemon) detectAPIVersion(ctx context.Context) error {
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var ver struct {
		APIVersion string `json:"ApiVersion"`
	}
	status, body, err := d.doJSON(reqCtx, http.MethodGet, "/version", nil, nil)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("docker /version returned HTTP %d", status)
	}
	if err := json.Unmarshal(body, &ver); err == nil && ver.APIVersion != "" {
		d.apiPrefix = "/v" + ver.APIVersion
	}
	return nil
}

func (d *dockerDaemon) resolveProject(ctx context.Context) string {
	if d.cfg.ComposeProject != "" {
		return d.cfg.ComposeProject
	}
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		return ""
	}
	info, err := d.inspectContainer(ctx, strings.TrimSpace(host))
	if err != nil {
		return ""
	}
	if project := info.Config.Labels["com.docker.compose.project"]; project != "" {
		d.cfg.ComposeProject = project
		return project
	}
	return ""
}

type containerSummary struct {
	ID     string            `json:"Id"`
	Names  []string          `json:"Names"`
	Image  string            `json:"Image"`
	State  string            `json:"State"`
	Labels map[string]string `json:"Labels"`
}

type containerInspect struct {
	ID              string          `json:"Id"`
	Name            string          `json:"Name"`
	Image           string          `json:"Image"`
	State           containerState  `json:"State"`
	Config          containerConfig `json:"Config"`
	HostConfig      json.RawMessage `json:"HostConfig"`
	NetworkSettings struct {
		Networks map[string]endpointConfig `json:"Networks"`
	} `json:"NetworkSettings"`
}

type containerState struct {
	Status     string `json:"Status"`
	Running    bool   `json:"Running"`
	Restarting bool   `json:"Restarting"`
	ExitCode   int    `json:"ExitCode"`
	Health     *struct {
		Status string `json:"Status"`
	} `json:"Health"`
}

type containerConfig struct {
	Hostname     string            `json:"Hostname,omitempty"`
	Domainname   string            `json:"Domainname,omitempty"`
	User         string            `json:"User,omitempty"`
	ExposedPorts map[string]any    `json:"ExposedPorts,omitempty"`
	Env          []string          `json:"Env,omitempty"`
	Cmd          []string          `json:"Cmd,omitempty"`
	Healthcheck  json.RawMessage   `json:"Healthcheck,omitempty"`
	Image        string            `json:"Image"`
	Volumes      map[string]any    `json:"Volumes,omitempty"`
	WorkingDir   string            `json:"WorkingDir,omitempty"`
	Entrypoint   []string          `json:"Entrypoint,omitempty"`
	Labels       map[string]string `json:"Labels,omitempty"`
	StopSignal   string            `json:"StopSignal,omitempty"`
	StopTimeout  *int              `json:"StopTimeout,omitempty"`
}

type endpointConfig struct {
	Aliases    []string `json:"Aliases,omitempty"`
	Links      []string `json:"Links,omitempty"`
	NetworkID  string   `json:"NetworkID,omitempty"`
	DriverOpts any      `json:"DriverOpts,omitempty"`
	GwPriority int      `json:"GwPriority,omitempty"`
}

func (d *dockerDaemon) findTargetContainer(ctx context.Context) (containerInspect, error) {
	if d.cfg.TargetContainer != "" {
		return d.inspectContainer(ctx, d.cfg.TargetContainer)
	}
	project := d.resolveProject(ctx)
	filters := map[string][]string{
		"label": {"com.docker.compose.service=" + d.cfg.TargetService},
	}
	if project != "" {
		filters["label"] = append(filters["label"], "com.docker.compose.project="+project)
	}
	filterJSON, _ := json.Marshal(filters)
	path := "/containers/json?all=true&filters=" + url.QueryEscape(string(filterJSON))
	status, body, err := d.doJSON(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return containerInspect{}, err
	}
	if status != http.StatusOK {
		return containerInspect{}, fmt.Errorf("list containers HTTP %d", status)
	}
	var list []containerSummary
	if err := json.Unmarshal(body, &list); err != nil {
		return containerInspect{}, err
	}
	var fallbackID string
	for _, item := range list {
		isRollback := slices.ContainsFunc(item.Names, func(n string) bool {
			return strings.HasSuffix(n, "-rollback")
		})
		if isRollback {
			continue
		}
		if item.State == "running" {
			return d.inspectContainer(ctx, item.ID)
		}
		if fallbackID == "" {
			fallbackID = item.ID
		}
	}
	if fallbackID != "" {
		return d.inspectContainer(ctx, fallbackID)
	}
	return containerInspect{}, errors.New("未找到账号服务容器")
}

func (d *dockerDaemon) recoverInterruptedRollback(ctx context.Context) {
	if _, err := d.findTargetContainer(ctx); err == nil {
		return
	}
	project := d.resolveProject(ctx)
	filters := map[string][]string{
		"label": {"com.docker.compose.service=" + d.cfg.TargetService},
	}
	if project != "" {
		filters["label"] = append(filters["label"], "com.docker.compose.project="+project)
	}
	filterJSON, _ := json.Marshal(filters)
	status, body, err := d.doJSON(ctx, http.MethodGet, "/containers/json?all=true&filters="+url.QueryEscape(string(filterJSON)), nil, nil)
	if err != nil || status != http.StatusOK {
		return
	}
	var list []containerSummary
	if json.Unmarshal(body, &list) != nil {
		return
	}
	for _, item := range list {
		for _, rawName := range item.Names {
			trimmed := strings.TrimPrefix(rawName, "/")
			if orig, ok := strings.CutSuffix(trimmed, "-rollback"); ok && orig != "" {
				d.cfg.Logger.Warn("recovering interrupted rollback container", "id", item.ID, "name", orig)
				_, _, _ = d.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(item.ID)+"/rename?name="+url.QueryEscape(orig), nil, nil)
				_, _, _ = d.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(item.ID)+"/start", nil, nil)
				return
			}
		}
	}
}

func (d *dockerDaemon) refreshTargetState(ctx context.Context) {
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	info, err := d.findTargetContainer(reqCtx)
	if err != nil {
		return
	}
	d.status.ContainerID = shortID(info.ID)
	d.status.ContainerName = strings.TrimPrefix(info.Name, "/")
	d.status.ContainerImage = info.Config.Image
	if digest := d.resolveRunningDigest(reqCtx, info); digest != "" {
		d.status.RunningDigest = digest
	}
}

func (d *dockerDaemon) resolveRunningDigest(ctx context.Context, info containerInspect) string {
	for _, entry := range info.Config.Env {
		if val, ok := strings.CutPrefix(entry, "QUIETDESK_RUNNING_IMAGE_DIGEST="); ok && ValidDigest(val) {
			return val
		}
	}
	if at := strings.IndexByte(info.Config.Image, '@'); at > 0 {
		if candidate := info.Config.Image[at+1:]; ValidDigest(candidate) {
			return candidate
		}
	}
	if info.Image == "" {
		return ""
	}
	status, body, err := d.doJSON(ctx, http.MethodGet, "/images/"+url.PathEscape(info.Image)+"/json", nil, nil)
	if err != nil || status != http.StatusOK {
		return ""
	}
	var img struct {
		RepoDigests []string `json:"RepoDigests"`
	}
	if json.Unmarshal(body, &img) != nil {
		return ""
	}
	prefix := d.cfg.AllowedRepo + "@"
	for _, rd := range img.RepoDigests {
		if after, ok := strings.CutPrefix(strings.ToLower(rd), prefix); ok && ValidDigest(after) {
			return after
		}
	}
	for _, rd := range img.RepoDigests {
		if at := strings.IndexByte(rd, '@'); at > 0 && ValidDigest(rd[at+1:]) {
			return rd[at+1:]
		}
	}
	return ""
}

func (d *dockerDaemon) inspectContainer(ctx context.Context, idOrName string) (containerInspect, error) {
	status, body, err := d.doJSON(ctx, http.MethodGet, "/containers/"+url.PathEscape(idOrName)+"/json", nil, nil)
	if err != nil {
		return containerInspect{}, err
	}
	if status != http.StatusOK {
		return containerInspect{}, fmt.Errorf("inspect container %s returned HTTP %d", idOrName, status)
	}
	var info containerInspect
	if err := json.Unmarshal(body, &info); err != nil {
		return containerInspect{}, err
	}
	return info, nil
}

func (d *dockerDaemon) executeUpgrade(ctx context.Context, req UpgradeRequest) {
	now := d.now()
	d.status.RequestID = req.ID
	d.status.TargetDigest = req.Digest
	d.status.TargetVersion = req.TargetVersion

	if now.Unix()-req.RequestedAt > 300 || req.RequestedAt-now.Unix() > 60 {
		d.finishUpgrade(ResultFailed, "升级请求已过期，请重新发起")
		return
	}
	_, _, normalizedReqRepo, err := ParseImageRepo(req.ImageRepo)
	if err != nil || normalizedReqRepo != d.cfg.AllowedRepo {
		d.finishUpgrade(ResultFailed, "升级请求的目标镜像仓库不在允许范围内")
		return
	}
	if !ValidDigest(req.Digest) {
		d.finishUpgrade(ResultFailed, "升级请求的镜像摘要格式无效")
		return
	}

	targetRef := d.cfg.AllowedRepo + "@" + req.Digest
	if d.cfg.AllowLocal && req.Tag != "" && ValidTag(req.Tag) {
		// In explicit local integration test mode, allow a pre-loaded repo@digest or repo:tag if local image exists.
		if !d.imageExists(ctx, targetRef) && d.imageExists(ctx, d.cfg.AllowedRepo+":"+req.Tag) {
			targetRef = d.cfg.AllowedRepo + ":" + req.Tag
		}
	}
	d.status.TargetImage = targetRef
	d.cfg.Logger.Info("starting container soft upgrade", "requestId", req.ID, "actor", req.Actor, "target", targetRef)

	d.setState(StatePulling, "正在拉取并校验新版本镜像…")
	// Give quietdesk-server time to finish sending the HTTP redirect response before container stop.
	select {
	case <-ctx.Done():
		return
	case <-time.After(d.cfg.PreStopDelay):
	}

	if !(d.cfg.AllowLocal && d.imageExists(ctx, targetRef)) {
		pullCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		pullErr := d.pullImage(pullCtx, d.cfg.AllowedRepo, req.Digest)
		cancel()
		if pullErr != nil {
			d.cfg.Logger.Error("image pull failed", "error", pullErr)
			d.finishUpgrade(ResultFailed, "拉取镜像失败："+pullErr.Error())
			return
		}
	}

	oldContainer, err := d.findTargetContainer(ctx)
	if err != nil {
		d.finishUpgrade(ResultFailed, "无法定位当前运行的服务容器："+err.Error())
		return
	}
	containerName := strings.TrimPrefix(oldContainer.Name, "/")
	if containerName == "" {
		d.finishUpgrade(ResultFailed, "当前服务容器名称为空，已中止升级")
		return
	}
	rollbackName := containerName + "-rollback"

	d.setState(StateRecreating, "镜像准备完成，正在平滑切换容器实例…")

	// Clean up any leftover rollback container from earlier runs.
	_, _, _ = d.doJSON(ctx, http.MethodDelete, "/containers/"+url.PathEscape(rollbackName)+"?force=true", nil, nil)

	stopStatus, _, stopErr := d.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(oldContainer.ID)+"/stop?t=10", nil, nil)
	if stopErr != nil || (stopStatus != http.StatusNoContent && stopStatus != http.StatusNotModified) {
		d.finishUpgrade(ResultFailed, "停止旧容器失败，未改动现有运行状态")
		return
	}

	renameStatus, _, renameErr := d.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(oldContainer.ID)+"/rename?name="+url.QueryEscape(rollbackName), nil, nil)
	if renameErr != nil || renameStatus != http.StatusNoContent {
		// Restart the original container immediately.
		_, _, _ = d.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(oldContainer.ID)+"/start", nil, nil)
		d.finishUpgrade(ResultFailed, "准备回滚快照失败，已恢复原容器运行")
		return
	}

	newID, createErr := d.createAndStartReplacement(ctx, oldContainer, containerName, targetRef, req.Digest)
	if createErr != nil {
		d.cfg.Logger.Error("replacement container start failed, rolling back", "error", createErr)
		d.rollback(ctx, oldContainer.ID, containerName, newID, "启动新容器失败："+createErr.Error())
		return
	}

	d.setState(StateVerifying, "新容器已启动，正在执行数据库与密钥健康检查…")
	if verifyErr := d.waitHealthy(ctx, newID); verifyErr != nil {
		d.cfg.Logger.Error("new container failed healthcheck, rolling back", "error", verifyErr)
		d.rollback(ctx, oldContainer.ID, containerName, newID, verifyErr.Error())
		return
	}

	_, _, _ = d.doJSON(ctx, http.MethodDelete, "/containers/"+url.PathEscape(oldContainer.ID)+"?force=true", nil, nil)
	d.status.RunningDigest = req.Digest
	d.refreshTargetState(ctx)
	label := req.Digest[:min(19, len(req.Digest))]
	if req.TargetVersion != "" {
		label = "v" + strings.TrimPrefix(req.TargetVersion, "v") + " (" + label + ")"
	}
	d.cfg.Logger.Info("container soft upgrade succeeded", "newContainerId", shortID(newID), "target", targetRef)
	d.finishUpgrade(ResultSucceeded, "已完成平滑升级并验证健康："+label)
}

func (d *dockerDaemon) rollback(ctx context.Context, oldID, origName, failedNewID, reason string) {
	d.setState(StateRollingBack, "检测到新容器异常，正在自动回滚至原容器…")
	if failedNewID != "" {
		_, _, _ = d.doJSON(ctx, http.MethodDelete, "/containers/"+url.PathEscape(failedNewID)+"?force=true", nil, nil)
	}
	_, _, _ = d.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(oldID)+"/rename?name="+url.QueryEscape(origName), nil, nil)
	_, _, _ = d.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(oldID)+"/start", nil, nil)
	d.refreshTargetState(ctx)
	d.finishUpgrade(ResultRolledBack, "升级未通过健康检查，已自动回滚至原版本（"+reason+"）")
}

func (d *dockerDaemon) inspectImageConfig(ctx context.Context, imageRef string) (containerConfig, bool) {
	if imageRef == "" {
		return containerConfig{}, false
	}
	status, body, err := d.doJSON(ctx, http.MethodGet, "/images/"+url.PathEscape(imageRef)+"/json", nil, nil)
	if err != nil || status != http.StatusOK {
		return containerConfig{}, false
	}
	var img struct {
		Config containerConfig `json:"Config"`
	}
	if json.Unmarshal(body, &img) != nil {
		return containerConfig{}, false
	}
	return img.Config, true
}

func (d *dockerDaemon) createAndStartReplacement(ctx context.Context, old containerInspect, name, targetRef, digest string) (string, error) {
	cfg := old.Config
	cfg.Image = targetRef
	if len(old.ID) >= 12 && cfg.Hostname == old.ID[:12] {
		cfg.Hostname = ""
	}
	if oldImgCfg, ok := d.inspectImageConfig(ctx, old.Image); ok {
		if slices.Equal(cfg.Cmd, oldImgCfg.Cmd) {
			cfg.Cmd = nil
		}
		if slices.Equal(cfg.Entrypoint, oldImgCfg.Entrypoint) {
			cfg.Entrypoint = nil
		}
	}
	if newImgCfg, ok := d.inspectImageConfig(ctx, targetRef); ok && len(newImgCfg.Labels) > 0 {
		merged := make(map[string]string, len(cfg.Labels)+len(newImgCfg.Labels))
		for k, v := range cfg.Labels {
			merged[k] = v
		}
		for k, v := range newImgCfg.Labels {
			if strings.HasPrefix(k, "org.opencontainers.image.") {
				merged[k] = v
			}
		}
		cfg.Labels = merged
	}
	cfg.Env = withEnvVar(cfg.Env, "QUIETDESK_RUNNING_IMAGE_DIGEST", digest)

	type networkingPayload struct {
		EndpointsConfig map[string]endpointConfig `json:"EndpointsConfig,omitempty"`
	}
	var primaryNetName string
	primaryEndpoints := map[string]endpointConfig{}
	type extraNetwork struct {
		id string
		ep endpointConfig
	}
	var extras []extraNetwork

	serviceAlias := cfg.Labels["com.docker.compose.service"]
	oldShort := shortID(old.ID)
	netNames := make([]string, 0, len(old.NetworkSettings.Networks))
	for netName := range old.NetworkSettings.Networks {
		netNames = append(netNames, netName)
	}
	slices.Sort(netNames)
	for i, netName := range netNames {
		origEP := old.NetworkSettings.Networks[netName]
		var cleanAliases []string
		for _, alias := range origEP.Aliases {
			if alias != "" && alias != oldShort && alias != old.ID && !slices.Contains(cleanAliases, alias) {
				cleanAliases = append(cleanAliases, alias)
			}
		}
		if serviceAlias != "" && !slices.Contains(cleanAliases, serviceAlias) {
			cleanAliases = append(cleanAliases, serviceAlias)
		}
		cleaned := endpointConfig{
			Aliases:    cleanAliases,
			Links:      origEP.Links,
			DriverOpts: origEP.DriverOpts,
			GwPriority: origEP.GwPriority,
		}
		if i == 0 {
			primaryNetName = netName
			primaryEndpoints[primaryNetName] = cleaned
		} else if origEP.NetworkID != "" {
			extras = append(extras, extraNetwork{id: origEP.NetworkID, ep: cleaned})
		} else {
			extras = append(extras, extraNetwork{id: netName, ep: cleaned})
		}
	}

	payload := struct {
		containerConfig
		HostConfig       json.RawMessage   `json:"HostConfig"`
		NetworkingConfig networkingPayload `json:"NetworkingConfig,omitempty"`
	}{
		containerConfig: cfg,
		HostConfig:      old.HostConfig,
	}
	if len(primaryEndpoints) > 0 {
		payload.NetworkingConfig = networkingPayload{EndpointsConfig: primaryEndpoints}
	}

	status, body, err := d.doJSON(ctx, http.MethodPost, "/containers/create?name="+url.QueryEscape(name), payload, nil)
	if err != nil {
		return "", err
	}
	if status != http.StatusCreated {
		return "", fmt.Errorf("create container HTTP %d: %s", status, truncateMsg(body))
	}
	var created struct {
		ID string `json:"Id"`
	}
	if err := json.Unmarshal(body, &created); err != nil || created.ID == "" {
		return "", errors.New("docker create returned empty container id")
	}

	for _, extra := range extras {
		connectPayload := struct {
			Container      string         `json:"Container"`
			EndpointConfig endpointConfig `json:"EndpointConfig"`
		}{
			Container:      created.ID,
			EndpointConfig: extra.ep,
		}
		cStatus, cBody, cErr := d.doJSON(ctx, http.MethodPost, "/networks/"+url.PathEscape(extra.id)+"/connect", connectPayload, nil)
		if cErr != nil || (cStatus != http.StatusOK && cStatus != http.StatusNoContent) {
			return created.ID, fmt.Errorf("connect network %s failed: %s", extra.id, truncateMsg(cBody))
		}
	}

	startStatus, startBody, startErr := d.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(created.ID)+"/start", nil, nil)
	if startErr != nil || (startStatus != http.StatusNoContent && startStatus != http.StatusNotModified) {
		return created.ID, fmt.Errorf("start container HTTP %d: %s", startStatus, truncateMsg(startBody))
	}
	return created.ID, nil
}

func (d *dockerDaemon) waitHealthy(ctx context.Context, containerID string) error {
	deadline := time.Now().Add(d.cfg.VerifyTimeout)
	noHealthcheckSeen := 0
	for time.Now().Before(deadline) {
		info, err := d.inspectContainer(ctx, containerID)
		if err != nil {
			return err
		}
		if !info.State.Running || info.State.Restarting || info.State.Status == "restarting" || info.State.Status == "exited" || info.State.Status == "dead" {
			return fmt.Errorf("容器异常退出或重启（状态 %s，退出码 %d）", info.State.Status, info.State.ExitCode)
		}
		if info.State.Health != nil {
			switch info.State.Health.Status {
			case "healthy":
				return nil
			case "unhealthy":
				return errors.New("容器健康检查报告 unhealthy")
			}
		} else {
			noHealthcheckSeen++
			if noHealthcheckSeen >= 3 {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return errors.New("等待新容器健康检查就绪超时")
}

func (d *dockerDaemon) imageExists(ctx context.Context, ref string) bool {
	status, _, err := d.doJSON(ctx, http.MethodGet, "/images/"+url.PathEscape(ref)+"/json", nil, nil)
	return err == nil && status == http.StatusOK
}

func (d *dockerDaemon) pullImage(ctx context.Context, repo, digest string) error {
	headers := map[string]string{}
	if tok := strings.TrimSpace(d.cfg.RegistryToken); tok != "" {
		host, _, _, _ := ParseImageRepo(repo)
		authJSON, _ := json.Marshal(map[string]string{
			"username":      "token",
			"password":      tok,
			"serveraddress": host,
		})
		headers["X-Registry-Auth"] = base64.URLEncoding.EncodeToString(authJSON)
	}
	path := fmt.Sprintf("/images/create?fromImage=%s&tag=%s", url.QueryEscape(repo), url.QueryEscape(digest))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://docker"+d.apiPrefix+path, nil)
	if err != nil {
		return err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := d.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return fmt.Errorf("HTTP %d: %s", res.StatusCode, truncateMsg(body))
	}
	scanner := bufio.NewScanner(io.LimitReader(res.Body, 8<<20))
	for scanner.Scan() {
		var event struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(scanner.Bytes(), &event) == nil && event.Error != "" {
			return errors.New(strings.TrimSpace(event.Error))
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	targetRef := repo + "@" + digest
	if !d.imageExists(ctx, targetRef) {
		return errors.New("镜像拉取后未在本地镜像库中找到对应摘要")
	}
	return nil
}

func (d *dockerDaemon) doJSON(ctx context.Context, method, path string, payload any, headers map[string]string) (int, []byte, error) {
	var bodyReader io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		bodyReader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+d.apiPrefix+path, bodyReader)
	if err != nil {
		return 0, nil, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := d.httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	return res.StatusCode, data, err
}

func withEnvVar(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			if !replaced {
				out = append(out, prefix+value)
				replaced = true
			}
			continue
		}
		out = append(out, entry)
	}
	if !replaced {
		out = append(out, prefix+value)
	}
	return out
}

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func truncateMsg(raw []byte) string {
	s := strings.TrimSpace(string(raw))
	if len(s) > 200 {
		return s[:200]
	}
	return s
}
