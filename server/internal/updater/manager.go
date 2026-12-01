package updater

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"time"
)

const checkCacheTTL = 5 * time.Minute

var (
	ErrDaemonOffline = errors.New("未检测到在线升级守护服务，请使用含 quietdesk-updater 的 Docker Compose 配置运行")
	ErrUpgradeBusy   = errors.New("当前已有升级任务正在执行，请等待完成后再试")
	ErrStaleDigest   = errors.New("目标镜像摘要已变化，请先重新检查更新后再确认升级")
)

// Snapshot represents the combined local, daemon, and remote registry state rendered in the Web console.
type Snapshot struct {
	LocalVersion     string       `json:"localVersion"`
	LocalRevision    string       `json:"localRevision,omitempty"`
	RunningDigest    string       `json:"runningDigest,omitempty"`
	RunningImage     string       `json:"runningImage,omitempty"`
	Repository       string       `json:"repository"`
	Tag              string       `json:"tag"`
	DaemonOnline     bool         `json:"daemonOnline"`
	DaemonBusy       bool         `json:"daemonBusy"`
	Daemon           DaemonStatus `json:"daemon"`
	RemoteChecked    bool         `json:"remoteChecked"`
	NotPublished     bool         `json:"notPublished"`
	CheckError       string       `json:"checkError,omitempty"`
	Remote           RemoteImage  `json:"remote"`
	UpdateAvailable  bool         `json:"updateAvailable"`
	CanTriggerUpdate bool         `json:"canTriggerUpdate"`
}

// Manager coordinates registry checks and IPC upgrade requests for the Web admin console.
type Manager struct {
	Version          string
	Revision         string
	RunningEnvDigest string
	IPCDir           string
	ImageRepo        string
	ImageTag         string
	AllowLocal       bool
	Registry         *RegistryClient
	Now              func() time.Time

	mu          sync.Mutex
	cached      RemoteImage
	hasCached   bool
	notPub      bool
	cachedErr   string
	lastChecked time.Time
}

// NewManagerFromEnv builds a Manager configured from standard environment variables.
func NewManagerFromEnv(version, revision string) (*Manager, error) {
	repo := strings.TrimSpace(os.Getenv("QUIETDESK_UPDATE_REPO"))
	if repo == "" {
		repo = DefaultImageRepo
	}
	_, _, normalizedRepo, err := ParseImageRepo(repo)
	if err != nil {
		return nil, err
	}
	tag := strings.TrimSpace(os.Getenv("QUIETDESK_UPDATE_TAG"))
	if tag == "" {
		tag = DefaultImageTag
	}
	if !ValidTag(tag) {
		return nil, ErrInvalidTag
	}
	ipcDir := strings.TrimSpace(os.Getenv("QUIETDESK_UPDATER_DIR"))
	if ipcDir == "" {
		ipcDir = DefaultIPCDir
	}
	allowLocal := os.Getenv("QUIETDESK_UPDATER_ALLOW_LOCAL") == "true"
	var bearer string
	if tokenFile := strings.TrimSpace(os.Getenv("QUIETDESK_UPDATE_TOKEN_FILE")); tokenFile != "" {
		loaded, loadErr := loadSecretFile(tokenFile)
		if loadErr != nil {
			return nil, loadErr
		}
		bearer = loaded
	}
	regClient := &RegistryClient{BearerToken: bearer}
	if allowLocal {
		if customURL := strings.TrimSpace(os.Getenv("QUIETDESK_UPDATE_REGISTRY_URL")); customURL != "" {
			regClient.RegistryURL = customURL
		}
	}
	return &Manager{
		Version:          version,
		Revision:         revision,
		RunningEnvDigest: strings.TrimSpace(os.Getenv("QUIETDESK_RUNNING_IMAGE_DIGEST")),
		IPCDir:           ipcDir,
		ImageRepo:        normalizedRepo,
		ImageTag:         tag,
		AllowLocal:       allowLocal,
		Registry:         regClient,
	}, nil
}

func loadSecretFile(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > 4096 {
		return "", errors.New("QUIETDESK_UPDATE_TOKEN_FILE must be a regular 0600 file")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", errors.New("cannot read QUIETDESK_UPDATE_TOKEN_FILE")
	}
	return strings.TrimSpace(string(raw)), nil
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) readDaemonStatus() DaemonStatus {
	if m.IPCDir == "" {
		return DaemonStatus{State: StateIdle}
	}
	var status DaemonStatus
	if err := ReadJSON(m.IPCDir, StatusFile, &status); err != nil {
		return DaemonStatus{State: StateIdle}
	}
	if status.State == "" {
		status.State = StateIdle
	}
	return status
}

// Inspect returns the current upgrade snapshot, optionally refreshing the remote registry metadata.
func (m *Manager) Inspect(ctx context.Context, forceRefresh bool) Snapshot {
	now := m.now()
	daemon := m.readDaemonStatus()
	online := daemon.IsOnline(now)
	busy := online && daemon.IsBusy()

	m.mu.Lock()
	needCheck := forceRefresh || (!m.hasCached && m.cachedErr == "" && !m.notPub && !busy) ||
		(!busy && !m.lastChecked.IsZero() && now.Sub(m.lastChecked) > checkCacheTTL)
	m.mu.Unlock()

	if needCheck && m.Registry != nil {
		checkCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		remote, err := m.Registry.CheckLatest(checkCtx, m.ImageRepo, m.ImageTag)
		cancel()

		m.mu.Lock()
		m.lastChecked = now
		switch {
		case err == nil:
			m.cached = remote
			m.hasCached = true
			m.notPub = false
			m.cachedErr = ""
		case errors.Is(err, ErrNotPublished):
			m.hasCached = false
			m.notPub = true
			m.cachedErr = ""
		default:
			m.cachedErr = err.Error()
		}
		m.mu.Unlock()
	}

	m.mu.Lock()
	remote := m.cached
	hasRemote := m.hasCached
	notPub := m.notPub
	checkErr := m.cachedErr
	m.mu.Unlock()

	runningDigest := daemon.RunningDigest
	if runningDigest == "" {
		runningDigest = m.RunningEnvDigest
	}

	updateAvailable := hasRemote && HasUpdate(m.Version, m.Revision, runningDigest, remote)
	var pending UpgradeRequest
	hasPending := m.IPCDir != "" && ReadJSON(m.IPCDir, RequestFile, &pending) == nil &&
		now.Unix()-pending.RequestedAt < 180
	if hasPending && online && !busy {
		busy = true
		daemon.State = StatePulling
		daemon.Message = "已提交升级指令，正在等待守护进程开始拉取镜像…"
	}

	return Snapshot{
		LocalVersion:     m.Version,
		LocalRevision:    m.Revision,
		RunningDigest:    runningDigest,
		RunningImage:     daemon.ContainerImage,
		Repository:       m.ImageRepo,
		Tag:              m.ImageTag,
		DaemonOnline:     online,
		DaemonBusy:       busy,
		Daemon:           daemon,
		RemoteChecked:    hasRemote,
		NotPublished:     notPub,
		CheckError:       checkErr,
		Remote:           remote,
		UpdateAvailable:  updateAvailable,
		CanTriggerUpdate: online && !busy && updateAvailable && ValidDigest(remote.Digest),
	}
}

// Trigger queues an upgrade request for the updater daemon after verifying readiness and digest match.
func (m *Manager) Trigger(actor, expectedDigest string) (UpgradeRequest, error) {
	now := m.now()
	daemon := m.readDaemonStatus()
	if !daemon.IsOnline(now) {
		return UpgradeRequest{}, ErrDaemonOffline
	}
	if daemon.IsBusy() {
		return UpgradeRequest{}, ErrUpgradeBusy
	}
	if daemon.AllowedRepo != "" && !strings.EqualFold(daemon.AllowedRepo, m.ImageRepo) {
		return UpgradeRequest{}, errors.New("升级守护进程配置的镜像仓库与当前服务不一致")
	}
	var existing UpgradeRequest
	if err := ReadJSON(m.IPCDir, RequestFile, &existing); err == nil && now.Unix()-existing.RequestedAt < 180 {
		return UpgradeRequest{}, ErrUpgradeBusy
	}

	expectedDigest = strings.TrimSpace(expectedDigest)
	if !ValidDigest(expectedDigest) {
		return UpgradeRequest{}, ErrInvalidDigest
	}

	m.mu.Lock()
	hasRemote := m.hasCached
	remote := m.cached
	m.mu.Unlock()
	if !hasRemote || remote.Digest != expectedDigest {
		return UpgradeRequest{}, ErrStaleDigest
	}

	id, err := randomHex(12)
	if err != nil {
		return UpgradeRequest{}, err
	}
	req := UpgradeRequest{
		ID:            id,
		RequestedAt:   now.Unix(),
		Actor:         actor,
		ImageRepo:     m.ImageRepo,
		Digest:        remote.Digest,
		Tag:           m.ImageTag,
		TargetVersion: remote.Version,
	}
	if err := WriteAtomicJSON(m.IPCDir, RequestFile, req); err != nil {
		return UpgradeRequest{}, errors.New("无法写入升级请求文件，请检查共享升级卷权限")
	}
	return req, nil
}
