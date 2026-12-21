package kernel

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"quietdesk/account/wire"
)

type LineConfig struct {
	ID, Kind, ControlURL, Hostname string
}

type NodeStatus struct {
	State, IP, AuthURL string
	Peers              int
	Problem            string
}

const (
	NodeProblemInvalidKey         = "invalidKey"
	NodeProblemControlUnavailable = "controlUnavailable"
	// NodeProblemDisconnected marks an enrolled, running node that has lost the control server or every DERP node.
	NodeProblemDisconnected = "disconnected"
)

const lineDisconnectedMessage = "线路连接中断，正在自动重连"

// lineRecoveryDelays spaces the rebind attempts of a running line that reports itself disconnected.
var lineRecoveryDelays = []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second, lineInterval}

type NodeController interface {
	Ensure(LineConfig) error
	Login(lineID, authKey string) (NodeStatus, error)
	Status(lineID string) (NodeStatus, error)
	PeerOnline(lineID string, ip netip.Addr) (found, online bool, err error)
	Share(port uint16, udp bool) error
	Open(lineID string, ip netip.Addr, port uint16) (uint16, error)
	Close(localPort uint16) error
	Stop(lineID string) error
	Logout(lineID string) error
	Remove(lineID string) error
	StopAll() error
}

// networkChangeHandler is implemented by controllers that can rebind running nodes to a new network.
type networkChangeHandler interface {
	NetworkChanged()
}

const lineInterval = 15 * time.Second

// lineSettlingPasses bounds the one-second checks made while a line is starting or joining.
const lineSettlingPasses = 30

var enrollmentDelays = [...]time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}
var errLine = Error{"line", "账号线路暂时不可用"}

type lineNodes struct {
	controller NodeController
	mu         sync.Mutex
	ports      map[uint16]*lineForward
}

type lineForward struct{ line, session string }

func (n *lineNodes) call(fn func(controller NodeController) error) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	return fn(n.controller)
}

func (n *lineNodes) forgetLineLocked(line string) {
	for port, owner := range n.ports {
		if owner.line == line {
			delete(n.ports, port)
		}
	}
}

func (n *lineNodes) stopAll() error {
	return n.call(func(controller NodeController) error {
		if err := controller.StopAll(); err != nil {
			return err
		}
		clear(n.ports)
		return nil
	})
}

type lineRuntime struct {
	line               wire.Line
	config             LineConfig
	ensured            bool
	startAttempted     bool
	running            bool
	registeredIP       string
	failures           int
	disconnected       int
	nextEnrollment     time.Time
	view               LineSnapshot
	interactiveStarted bool
}

type lineUpdate struct {
	views    []LineSnapshot
	routes   []wire.Line
	presence []wire.PresenceLine
}

type lineOwner struct {
	client     *apiClient
	account    string
	generation uint64
}

type linePass struct {
	active           session
	owner            lineOwner
	lines            []wire.Line
	publicNetwork    PublicNetworkSnapshot
	hasPublicNetwork bool
	disabled         map[string]bool
	logins           map[string]lineLoginRequest
	host             HostStatus
	epoch            uint64
	refresh          bool
	networkChanged   bool
	stop             context.CancelFunc
}

func defaultLocalPrefixes() []netip.Prefix {
	interfaces, _ := net.Interfaces()
	var prefixes []netip.Prefix
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&(net.FlagPointToPoint|net.FlagLoopback) != 0 {
			continue
		}
		addresses, _ := iface.Addrs()
		for _, address := range addresses {
			prefix, err := netip.ParsePrefix(address.String())
			if err == nil && prefix.Bits() > 0 && prefix.Addr().IsGlobalUnicast() {
				prefixes = append(prefixes, prefix)
			}
		}
	}
	return prefixes
}

func (k *Kernel) linePassLocked() linePass {
	pass := linePass{epoch: k.lineEpoch}
	if k.state.Account != nil && !k.loggingOut {
		pass.owner = lineOwner{k.client, k.state.Account.ID, k.generation}
		pass.lines = slices.Clone(k.state.Lines)
		pass.publicNetwork, pass.hasPublicNetwork = k.effectivePublicNetworkLocked()
		pass.disabled = k.state.DisabledLines
		pass.logins = maps.Clone(k.lineLogins)
	}
	if pass.owner.client != nil && k.phase == LoggedIn && k.maintenanceAllowed() {
		ctx, stop := context.WithCancel(k.work)
		k.cancelLinePass = stop
		pass.active, pass.stop = k.sessionLocked(ctx), stop
		pass.host = k.host
		pass.refresh = k.lineRefresh
		pass.networkChanged, k.lineNetworkChanged = k.lineNetworkChanged, false
	}
	return pass
}

func (k *Kernel) SetLineEnabled(line string, enabled bool) error {
	if !wire.ValidLineID(line) {
		return ErrInvalid
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if _, err := k.lineSessionLocked(); err != nil {
		return err
	}
	if !slices.ContainsFunc(k.state.Lines, func(item wire.Line) bool { return item.ID == line }) {
		return ErrNotFound
	}
	if enabled == !k.state.DisabledLines[line] {
		return nil
	}
	next := k.state
	next.DisabledLines = make(map[string]bool, len(next.DisabledLines)+1)
	for id, disabled := range k.state.DisabledLines {
		next.DisabledLines[id] = disabled
	}
	if enabled {
		delete(next.DisabledLines, line)
	} else {
		next.DisabledLines[line] = true
	}
	if err := k.storeLocked(next); err != nil {
		return err
	}
	if !enabled {
		k.forgetLineProbeLocked(line)
	}
	delete(k.lineLogins, line)
	k.invalidateLinesLocked()
	k.notifyLocked()
	return nil
}

func (k *Kernel) lineSessionLocked() (session, error) {
	if k.closed || k.loggingOut || k.phase != LoggedIn || k.state.Account == nil {
		return session{}, ErrNotLogged
	}
	return k.sessionLocked(k.work), nil
}

func (k *Kernel) watchLines() {
	runtime := map[string]*lineRuntime{}
	var previousOwner lineOwner
	var fetchAt time.Time
	activePreviously := false
	catalogConfirmed := false
	settlingPasses := 0
	defer k.nodes.stopAll()
	for {
		k.mu.Lock()
		if k.state.LinesCleanupPending && !k.closed {
			if k.retryLineCleanupLocked() != nil {
				k.mu.Unlock()
				if !k.sleep(k.ctx, lineInterval) {
					return
				}
				continue
			}
		}
		changed := k.changed
		pass := k.linePassLocked()
		k.mu.Unlock()
		if k.ctx.Err() != nil {
			return
		}
		isActive := pass.active.ctx != nil
		if (pass.owner != previousOwner || !isActive) && activePreviously {
			if pass.owner == previousOwner {
				k.samplePublicUsage(k.ctx, "")
			}
			if err := k.nodes.stopAll(); err != nil {
				k.publishLineUpdate(pass, pausedLines(pass, true))
				if pass.stop != nil {
					pass.stop()
				}
				if !k.sleep(k.ctx, lineInterval) {
					return
				}
				continue
			}
			for _, r := range runtime {
				r.ensured = false
				r.startAttempted = false
				r.running = false
				r.registeredIP = ""
				r.interactiveStarted = false
			}
			activePreviously = false
			catalogConfirmed = false
			fetchAt = time.Time{}
		}
		if pass.owner != previousOwner {
			clear(runtime)
			// Retain enough cached identity to remove old personal or deleted public nodes after an app restart.
			for _, line := range pass.lines {
				if line.Kind != "platform" || line.NodeID != "" {
					runtime[line.ID] = &lineRuntime{line: line, config: lineConfig(line)}
				}
			}
			fetchAt = time.Time{}
			previousOwner = pass.owner
		}
		if isActive {
			activePreviously = true
			if pass.networkChanged {
				// The sockets of the old network are gone; let every running node rebind and retry at once.
				if handler, ok := k.nodes.controller.(networkChangeHandler); ok {
					_ = k.nodes.call(func(NodeController) error { handler.NetworkChanged(); return nil })
				}
				for _, r := range runtime {
					r.failures, r.disconnected, r.nextEnrollment = 0, 0, time.Time{}
				}
				settlingPasses = 0
			}
			if pass.refresh || !k.clock.Now().Before(fetchAt) {
				fetchAt = k.clock.Now().Add(lineInterval)
				if lines, policy, nodes, err := k.fetchLines(pass.active); err == nil {
					if k.cacheLines(pass, lines, policy, nodes) {
						catalogConfirmed = true
						pass.lines = lines
						k.mu.Lock()
						pass.publicNetwork, pass.hasPublicNetwork = k.effectivePublicNetworkLocked()
						k.mu.Unlock()
					} else if pass.active.ctx.Err() == nil {
						// A storage error must not leave a previously allowed public node online.
						catalogConfirmed = false
					}
				} else if pass.active.ctx.Err() != nil {
					fetchAt = time.Time{}
				} else {
					k.lineFetchFailed(pass)
				}
			}
			// A cached assignment can outlive its permission. After startup or
			// suspension wait for one valid catalog before starting public nodes.
			// A transient refresh failure must not tear down a live session.
			if !catalogConfirmed {
				for i, line := range pass.lines {
					if line.Kind == "platform" && line.Available {
						pass.lines[i].Available, pass.lines[i].Reason = false, "pending_policy"
					}
				}
			}
			k.publishLineUpdate(pass, k.reconcileLines(pass, runtime))
			pass.stop()
		} else {
			k.publishLineUpdate(pass, pausedLines(pass, false))
		}
		next := lineInterval
		settling := false
		for _, r := range runtime {
			if r.interactiveStarted && r.view.State == "needsLogin" && r.view.AuthURL == "" {
				next = time.Second
				break
			}
			// A line that is still coming up is checked again shortly, so a cold start does not wait a full interval per step.
			if isActive && r.failures == 0 && (r.view.State == "starting" || r.view.State == "needsLogin" && r.line.Enrollment != "interactive" ||
				r.view.State == "running" && r.registeredIP != r.view.IP) {
				settling = true
			}
		}
		// A running line that lost its servers is told to rebind and is rechecked with a growing delay;
		// the node stays up, so its address and sessions over a still-working path survive.
		recovering := 0
		for _, r := range runtime {
			if isActive && r.running {
				recovering = max(recovering, r.disconnected)
			}
		}
		if recovering > 0 {
			if handler, ok := k.nodes.controller.(networkChangeHandler); ok {
				_ = k.nodes.call(func(NodeController) error { handler.NetworkChanged(); return nil })
			}
			next = min(next, lineRecoveryDelays[min(recovering, len(lineRecoveryDelays))-1])
		}
		if !settling {
			settlingPasses = 0
		} else if settlingPasses < lineSettlingPasses {
			settlingPasses++
			next = time.Second
		}
		select {
		case <-k.ctx.Done():
			return
		case <-changed:
		case <-k.clock.After(next):
		}
	}
}

func pausedLines(pass linePass, failed bool) lineUpdate {
	var update lineUpdate
	for _, line := range pass.lines {
		view := newLineView(line, !pass.disabled[line.ID])
		switch {
		case failed:
			view.State, view.Message = "error", "账号线路停止失败，正在重试"
		case !view.Enabled:
			view.State, view.Message = "disabled", "本机已停用此线路"
		case !line.Available:
			view.State, view.Message = "unavailable", lineReason(line)
		case isInactiveFixedPlatform(pass, line):
			view.State, view.Message = "disabled", "当前已固定使用其他公共节点"
		default:
			view.State, view.Message = "disabled", "账号线路已暂停"
		}
		update.views = append(update.views, view)
	}
	return update
}

func (k *Kernel) fetchLines(active session) ([]wire.Line, *wire.PublicNetworkPolicy, []wire.PlatformRelayNode, error) {
	var output struct {
		Rev            int64                     `json:"rev"`
		Lines          []wire.Line               `json:"lines"`
		PublicNetwork  *wire.PublicNetworkPolicy `json:"publicNetwork"`
		PlatformRelays json.RawMessage           `json:"platformRelays"`
	}
	if err := k.deviceRequest(active.ctx, active, http.MethodGet, "/lines", nil, &output); err != nil {
		return nil, nil, nil, err
	}
	if output.Rev < 0 || output.Lines == nil || len(output.Lines) > wire.MaxLines {
		return nil, nil, nil, ErrInternal
	}
	var policy *wire.PublicNetworkPolicy
	if output.PublicNetwork != nil {
		if !output.PublicNetwork.Valid() {
			return nil, nil, nil, ErrInternal
		}
		mode, fixedID, allow := output.PublicNetwork.Effective()
		policy = &wire.PublicNetworkPolicy{Mode: mode, FixedNodeID: fixedID, AllowClientOverride: &allow}
	}
	seen := make(map[string]bool, len(output.Lines))
	result := make([]wire.Line, 0, len(output.Lines))
	k.mu.Lock()
	number, deviceName := k.state.Device.NID, k.state.Device.Name
	k.mu.Unlock()
	expectedHostname := "qd-" + strconv.Itoa(number)
	personalHostname := personalLineHostname(deviceName, number)
	kinds := make(map[string]bool, 2)
	platformCount := 0
	legacyPlatform := false
	multiPlatform := false
	for _, line := range output.Lines {
		if !wire.ValidLineID(line.ID) || seen[line.ID] {
			return nil, nil, nil, ErrInternal
		}
		seen[line.ID] = true
		switch line.Kind {
		case "platform":
			if !wire.IsPlatformLineID(line.ID) || line.Enrollment != "managed" || !wire.ValidDeviceName(line.Name) ||
				(line.Available && (!wire.ValidServerURL(line.ControlURL, k.loopback) || line.Hostname != expectedHostname)) {
				return nil, nil, nil, ErrInternal
			}
			platformCount++
			if nodeID, isMulti := wire.PlatformInstanceID(line.ID); isMulti {
				if line.NodeID != nodeID {
					return nil, nil, nil, ErrInternal
				}
				multiPlatform = true
			} else {
				if line.NodeID != "" {
					return nil, nil, nil, ErrInternal
				}
				legacyPlatform = true
			}
			if (legacyPlatform && multiPlatform) || platformCount > wire.MaxPlatformLines {
				return nil, nil, nil, ErrInternal
			}
		case "headscale", "tailscale":
			if kinds[line.Kind] || !validPersonalLine(line, k.loopback) {
				return nil, nil, nil, ErrInternal
			}
			kinds[line.Kind] = true
			line.Hostname = personalHostname
		default:
			// An older kernel can still reach the public network when new line kinds are added.
			continue
		}
		result = append(result, line)
	}
	slices.SortFunc(result, func(a, b wire.Line) int {
		if a.Priority == b.Priority {
			return strings.Compare(a.ID, b.ID)
		}
		if a.Priority < b.Priority {
			return -1
		}
		return 1
	})
	return result, policy, parsePlatformRelays(output.PlatformRelays), nil
}

func (k *Kernel) cacheLines(pass linePass, lines []wire.Line, policy *wire.PublicNetworkPolicy, nodes []wire.PlatformRelayNode) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.sessionCurrentLocked(pass.active) || k.phase != LoggedIn || k.loggingOut || !k.maintenanceAllowed() || pass.epoch != k.lineEpoch {
		return false
	}
	k.lineRefresh = false
	if !slices.Equal(k.platformRelays, nodes) {
		k.platformRelays = nodes
		k.refreshLocked()
	}
	if reflect.DeepEqual(lines, k.state.Lines) && reflect.DeepEqual(policy, k.state.PublicNetworkPolicy) {
		return true
	}
	for id, probe := range k.lineLatencies {
		if !slices.ContainsFunc(lines, func(line wire.Line) bool {
			return line.ID == id && line.Available && line.ControlURL == probe.controlURL
		}) {
			k.forgetLineProbeLocked(id)
		}
	}
	next := k.state
	next.Lines = lines
	next.PublicNetworkPolicy = policy
	if err := k.storeLocked(next); err != nil {
		return false
	}
	return true
}

func (k *Kernel) lineFetchFailed(pass linePass) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.sessionCurrentLocked(pass.active) && pass.epoch == k.lineEpoch {
		k.lineRefresh = false
	}
}

func newLineView(line wire.Line, enabled bool) LineSnapshot {
	return LineSnapshot{
		ID: line.ID, Kind: line.Kind, Name: line.Name, NodeID: line.NodeID, Enrollment: line.Enrollment, Enabled: enabled,
		ControlURL: line.ControlURL, CredentialExpiresAt: line.CredentialExpiresAt,
	}
}

func lineReason(line wire.Line) string {
	switch line.Reason {
	case "pending_policy":
		return "等待账号服务确认公共网络权限"
	case "capacity":
		return "公共网络容量已满"
	case "disabled":
		if line.Kind == "platform" {
			if line.ControlURL == "" {
				return "账号无权使用公共网络"
			}
			return "公共网络实例已停用"
		}
		return "此线路已停用"
	case "unhealthy":
		if line.Kind == "platform" {
			return "公共网络实例暂不可用"
		}
		return "组网服务暂不可用"
	case "credential_expired":
		return "共享接入密钥已过期"
	default:
		return "此线路暂不可用"
	}
}

func (k *Kernel) linePassCurrent(pass linePass) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.sessionCurrentLocked(pass.active) && k.phase == LoggedIn && !k.loggingOut && k.maintenanceAllowed() && k.lineEpoch == pass.epoch
}

func (k *Kernel) reconcileLines(pass linePass, runtime map[string]*lineRuntime) lineUpdate {
	var update lineUpdate
	var lifecycleError bool
	publicDenied := false
	known := make(map[string]bool, len(pass.lines))
	for _, line := range pass.lines {
		if !k.linePassCurrent(pass) {
			return update
		}
		known[line.ID] = true
		if line.ID == "platform" && !line.Available && line.Reason == "disabled" && line.ControlURL == "" {
			publicDenied = true
		}
		r := runtime[line.ID]
		if r == nil {
			r = &lineRuntime{}
			runtime[line.ID] = r
		}
		changedConfig := line.ControlURL != r.line.ControlURL || line.Enrollment != r.line.Enrollment
		if changedConfig {
			r.interactiveStarted, r.registeredIP = false, ""
			r.failures, r.nextEnrollment = 0, time.Time{}
		}
		if line.Kind != "platform" {
			if line.CredentialExpiresAt != nil && *line.CredentialExpiresAt <= pass.active.client.now().Unix() && line.Available {
				line.Available, line.Reason = false, "credential_expired"
			}
			if pass.refresh || line.Available != r.line.Available || !sameLineExpiry(line, r.line) {
				r.failures, r.nextEnrollment = 0, time.Time{}
			}
		}
		r.line = line
		r.view = newLineView(line, !pass.disabled[line.ID])
		k.reconcileLine(pass, r)
		if r.view.State == "error" && (!r.view.Enabled || !line.Available || isInactiveFixedPlatform(pass, line)) {
			lifecycleError = true
		}
		update.views = append(update.views, r.view)
		if r.running && r.view.State == "running" {
			update.routes = append(update.routes, r.line)
			if r.registeredIP == r.view.IP {
				update.presence = append(update.presence, wire.PresenceLine{Line: line.ID, IP: r.view.IP, State: "running"})
			}
		}
	}
	for id, r := range runtime {
		if !known[id] {
			// An account denial replaces all individual nodes with one disabled
			// entry. Stop them without logging out (which can restart a stopped node).
			if publicDenied && r.line.Kind == "platform" {
				r.line.Available, r.line.Reason = false, "disabled"
				r.view = newLineView(r.line, !pass.disabled[id])
				k.reconcileLine(pass, r)
				if r.view.State == "error" {
					lifecycleError = true
					update.views = append(update.views, r.view)
				}
				continue
			}
			k.takeLineLogin(pass, r.line)
			if err := k.removeLine(id); err != nil {
				lifecycleError = true
				r.view.State, r.view.Message = "error", "账号线路清理失败，正在重试"
				update.views = append(update.views, r.view)
			} else {
				delete(runtime, id)
			}
		}
	}
	if (!lifecycleError || !pass.host.Sharing) && k.linePassCurrent(pass) {
		port, udp := uint16(0), false
		if pass.host.Sharing {
			port, udp = uint16(pass.host.Port), pass.host.UDP
		}
		if err := k.nodes.call(func(c NodeController) error { return c.Share(port, udp) }); err != nil {
			for i := range update.views {
				if update.views[i].State == "running" {
					update.views[i].Message = "账号线路已在线，发布共享端口失败"
				}
			}
		}
	}
	return update
}

func (k *Kernel) removeLine(id string) error {
	k.samplePublicUsage(k.ctx, id)
	return k.nodes.call(func(c NodeController) error {
		if err := c.Logout(id); err != nil {
			stopErr := c.Stop(id)
			if stopErr == nil {
				k.nodes.forgetLineLocked(id)
			}
			return errors.Join(err, stopErr)
		}
		if err := c.Remove(id); err != nil {
			return err
		}
		k.nodes.forgetLineLocked(id)
		return nil
	})
}

func (k *Kernel) stopLine(id string) error {
	k.samplePublicUsage(k.ctx, id)
	return k.nodes.call(func(c NodeController) error {
		if err := c.Stop(id); err != nil {
			return err
		}
		k.nodes.forgetLineLocked(id)
		return nil
	})
}

func (k *Kernel) reconcileLine(pass linePass, r *lineRuntime) {
	line := r.line
	view := &r.view
	inactiveFixed := isInactiveFixedPlatform(pass, line)
	switch {
	case !view.Enabled || !line.Available || inactiveFixed:
		k.takeLineLogin(pass, line)
		r.interactiveStarted = false
		switch {
		case line.Kind != "platform" && !line.Available && line.Reason == "disabled":
			if r.config.ID != "" {
				if err := k.removeLine(line.ID); err != nil {
					view.State, view.Message = "error", "账号线路清理失败，正在重试"
					return
				}
				r.config = LineConfig{}
			}
		case r.startAttempted:
			if err := k.stopLine(line.ID); err != nil {
				view.State, view.Message = "error", "账号线路停止失败，正在重试"
				return
			}
		}
		r.ensured, r.startAttempted, r.running, r.registeredIP = false, false, false, ""
		if !view.Enabled {
			view.State, view.Message = "disabled", "本机已停用此线路"
		} else if !line.Available {
			view.State, view.Message = "unavailable", lineReason(line)
		} else {
			view.State, view.Message = "disabled", "当前已固定使用其他公共节点"
		}
		return
	}
	config := lineConfig(line)
	if err := k.ensureLine(r, config); err != nil {
		view.State, view.Message = "error", "无法启动账号线路"
		return
	}
	status, err := k.lineStatus(pass, r)
	if err != nil {
		view.State, view.Message = "error", "无法读取账号线路状态"
		if errors.Is(err, wire.ErrInvalidTailnetAuthURL) {
			view.Message = wire.ErrInvalidTailnetAuthURL.Error()
		} else if line.Kind != "platform" {
			view.Message = "无法连接组网控制服务器"
		}
		r.running = false
		return
	}
	if status.State == "NeedsLogin" && line.Enrollment != "interactive" {
		r.running, r.registeredIP = false, ""
		if k.clock.Now().Before(r.nextEnrollment) {
			view.State, view.Message = "needsLogin", "正在等待账号入网"
			if line.Kind != "platform" && r.setProblem(status.Problem) {
				return
			}
			if r.failures > 0 {
				view.State, view.Message = "error", r.enrollmentMessage()
			}
			return
		}
		status, err = k.enrollLine(pass, r)
		if err != nil {
			view.State, view.Message = "error", r.enrollmentMessage()
			return
		}
	}
	if line.Kind != "platform" && status.State != "Running" && r.setProblem(status.Problem) {
		return
	}
	k.setNodeStatus(pass, r, status)
}

func (k *Kernel) ensureLine(r *lineRuntime, config LineConfig) error {
	if r.ensured && r.config == config {
		return nil
	}
	if r.config.ID != "" && r.config != config {
		if err := k.removeLine(r.config.ID); err != nil {
			return err
		}
		r.ensured, r.startAttempted, r.running, r.registeredIP = false, false, false, ""
	}
	// Keep the attempted configuration even if the adapter could only partly initialize it.
	r.config = config
	r.startAttempted = true
	if err := k.nodes.call(func(c NodeController) error { return c.Ensure(config) }); err != nil {
		return err
	}
	r.ensured = true
	return nil
}

func (k *Kernel) enrollLine(pass linePass, r *lineRuntime) (status NodeStatus, err error) {
	started := k.clock.Now()
	previousRetryAt := r.nextEnrollment
	r.nextEnrollment = started.Add(time.Minute)
	defer func() {
		switch {
		case err == nil:
		case errors.Is(err, context.Canceled) && pass.active.ctx.Err() != nil:
			// A refresh can supersede a request after the server assigns its control URL.
			r.nextEnrollment = previousRetryAt
		default:
			r.nextEnrollment = started.Add(enrollmentDelays[min(r.failures, len(enrollmentDelays)-1)])
			r.failures++
		}
	}()
	var result wire.LineEnrollResponse
	if err = k.deviceRequest(pass.active.ctx, pass.active, http.MethodPost, "/lines/"+r.line.ID+"/enroll", wire.EmptyRequest{}, &result); err != nil {
		return
	}
	now := pass.active.client.now().Unix()
	if result.Mode != "authKey" || result.AuthKey == "" || len(result.AuthKey) > 1024 || result.ExpiresAt <= now {
		return status, ErrInternal
	}
	if r.line.Kind != "platform" {
		if result.ControlURL != "" && result.ControlURL != r.line.ControlURL ||
			r.line.CredentialExpiresAt != nil && *r.line.CredentialExpiresAt != result.ExpiresAt {
			return status, errLine
		}
		return k.applyLineKey(pass, r, result.AuthKey)
	}
	origin := result.ControlURL
	if origin == "" {
		var lines []wire.Line
		lines, _, _, err = k.fetchLines(pass.active)
		if err != nil {
			return
		}
		for _, line := range lines {
			if line.ID == r.line.ID && line.Available {
				origin = line.ControlURL
				break
			}
		}
	}
	if !wire.ValidServerURL(origin, k.loopback) {
		return status, errLine
	}
	if !k.linePassCurrent(pass) {
		return status, context.Canceled
	}
	if origin != r.line.ControlURL {
		r.line.ControlURL = origin
		if err = k.ensureLine(r, LineConfig{r.line.ID, r.line.Kind, origin, r.line.Hostname}); err != nil {
			return
		}
		k.updateAssignedOrigin(pass, r.line)
	}
	return k.applyLineKey(pass, r, result.AuthKey)
}

func (k *Kernel) applyLineKey(pass linePass, r *lineRuntime, authKey string) (status NodeStatus, err error) {
	if !k.linePassCurrent(pass) {
		return status, context.Canceled
	}
	err = k.nodes.call(func(c NodeController) error {
		if err := pass.active.ctx.Err(); err != nil {
			return err
		}
		status, err = c.Login(r.line.ID, authKey)
		return err
	})
	return
}

func (k *Kernel) updateAssignedOrigin(pass linePass, assigned wire.Line) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.sessionCurrentLocked(pass.active) || k.lineEpoch != pass.epoch {
		return
	}
	next := k.state
	next.Lines = slices.Clone(next.Lines)
	for i, line := range next.Lines {
		if line.ID == assigned.ID {
			next.Lines[i].ControlURL = assigned.ControlURL
			_ = k.storeLocked(next)
			break
		}
	}
}

func (k *Kernel) setNodeStatus(pass linePass, r *lineRuntime, status NodeStatus) {
	view := &r.view
	r.running = false
	switch status.State {
	case "Running":
		r.interactiveStarted = false
		ip, err := netip.ParseAddr(status.IP)
		if err != nil || ip.Zone() != "" || !ip.IsGlobalUnicast() {
			view.State, view.Message = "error", "账号线路未取得有效地址"
			return
		}
		r.running = true
		view.State, view.IP, view.Peers = "running", ip.Unmap().String(), max(0, status.Peers)
		r.failures = 0
		if status.Problem == NodeProblemDisconnected {
			r.disconnected++
			view.Message = lineDisconnectedMessage
		} else {
			r.disconnected = 0
		}
		if r.registeredIP != view.IP && k.linePassCurrent(pass) {
			var response wire.LineNodeResponse
			err := k.deviceRequest(pass.active.ctx, pass.active, http.MethodPost, "/lines/"+r.line.ID+"/node",
				wire.LineNodeRequest{IP: view.IP, Hostname: r.line.Hostname}, &response)
			if err == nil && response.OK && (r.line.Kind != "platform" || response.Verified) {
				r.registeredIP = view.IP
			} else if r.line.Kind == "platform" {
				view.Message = "线路已入网，正在核验本机地址"
			} else {
				view.Message = "线路已入网，正在上报本机地址"
			}
		}
	case "NeedsMachineAuth":
		r.interactiveStarted = false
		view.State, view.Message = "needsApproval", "等待管理员批准设备"
	case "NeedsLogin":
		if r.line.Enrollment == "interactive" {
			k.setInteractiveView(r, status.AuthURL)
		} else {
			view.State, view.Message = "needsLogin", "正在等待账号入网"
		}
	case "Starting", "Stopped", "NoState":
		if r.line.Enrollment == "interactive" && r.interactiveStarted && status.AuthURL != "" {
			k.setInteractiveView(r, status.AuthURL)
		} else {
			view.State, view.Message = "starting", "正在启动账号线路"
		}
	default:
		view.State, view.Message = "error", "无法读取账号线路状态"
	}
	if status.State != "Running" {
		r.registeredIP = ""
	}
}

func (k *Kernel) publishLineUpdate(pass linePass, update lineUpdate) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.closed || k.lineEpoch != pass.epoch {
		return
	}
	if pass.active.ctx != nil && (!k.sessionCurrentLocked(pass.active) || !k.maintenanceAllowed() || k.loggingOut) {
		return
	}
	k.applyAndScheduleProbesLocked(pass, &update)
	if !reflect.DeepEqual(k.linePresence, update.presence) {
		k.linePresence = update.presence
		k.signalPresence()
	}
	k.lineViews, k.lineRoutes = update.views, update.routes
	if pass.active.ctx != nil {
		_ = k.syncLineExpiryNoticesLocked(pass.lines, pass.active.client.now())
	}
	k.refreshLocked()
}

func (k *Kernel) resetLineStateLocked() error {
	for id := range k.lineLatencies {
		k.forgetLineProbeLocked(id)
	}
	k.lineViews, k.lineRoutes, k.linePresence, k.lineLatencies = nil, nil, nil, nil
	clear(k.lineLogins)
	if k.nodes != nil {
		return k.nodes.stopAll()
	}
	return nil
}

// NetworkChanged is called by the platform when the default network changes or returns.
// It rechecks every account line immediately instead of waiting for the next interval.
func (k *Kernel) NetworkChanged() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.closed {
		return ErrInternal
	}
	if k.nodes != nil {
		k.lineNetworkChanged = true
		k.lineRefresh = true
		k.invalidateLinesLocked()
		k.notifyLocked()
	}
	return nil
}

func (k *Kernel) invalidateLinesLocked() {
	k.lineEpoch++
	if k.cancelLinePass != nil {
		k.cancelLinePass()
		k.cancelLinePass = nil
	}
}

func (k *Kernel) signalLineRefresh(active session) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.nodes != nil && k.sessionCurrentLocked(active) {
		k.invalidateLinesLocked()
		k.lineRefresh = true
		k.notifyLocked()
	}
}

func (k *Kernel) retryLineCleanupLocked() error {
	if err := k.nodes.stopAll(); err != nil {
		return err
	}
	if err := os.RemoveAll(filepath.Join(k.store.dir, "lines")); err != nil {
		return err
	}
	next := k.state
	next.LinesCleanupPending = false
	return k.storeLocked(next)
}
