package accountnode

import (
	"context"
	"errors"
	"math"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/google/uuid"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
	"quietdesk/tailnet/internal/node"

	"tailscale.com/client/local"
	"tailscale.com/ipn"
	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"
	"tailscale.com/types/logger"
	"tailscale.com/util/dnsname"
)

var (
	_ kernel.NodeController = (*Controller)(nil)
	_ kernel.PeerPinger     = (*Controller)(nil)
)

type Controller struct {
	mu            sync.Mutex
	lifetime      context.Context
	root          string
	allowLoopback bool
	lines         map[string]*entry
	forwards      map[uint16]string
}

type entry struct {
	config    kernel.LineConfig
	helper    *node.Helper
	usageBoot string
}

func New(lifetime context.Context, stateDir string, allowLoopbackHTTP bool) *Controller {
	return &Controller{lifetime: lifetime, root: filepath.Join(stateDir, "lines"), allowLoopback: allowLoopbackHTTP,
		lines: make(map[string]*entry), forwards: make(map[uint16]string)}
}

func (c *Controller) Ensure(config kernel.LineConfig) error {
	if !wire.ValidLineID(config.ID) || !filepath.IsAbs(c.root) ||
		wire.IsPlatformLineID(config.ID) != (config.Kind == "platform") {
		return kernel.ErrInvalid
	}
	switch config.Kind {
	case "platform":
		if !wire.ValidServerURL(config.ControlURL, c.allowLoopback) {
			return kernel.ErrInvalid
		}
	case "headscale":
		if !wire.ValidTailnetControlURL(config.ControlURL, c.allowLoopback) {
			return kernel.ErrInvalid
		}
	case "tailscale":
		if config.ControlURL != "" {
			return kernel.ErrInvalid
		}
	default:
		return kernel.ErrInvalid
	}
	config.Hostname = dnsname.SanitizeHostname(config.Hostname)
	if config.Hostname == "" {
		return kernel.ErrInvalid
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.lifetime.Err(); err != nil {
		return err
	}
	line := c.lines[config.ID]
	if line == nil {
		line = &entry{config: config}
		c.lines[config.ID] = line
	} else if line.config != config {
		return errors.New("账号线路配置已改变，请先移除此线路")
	}
	return c.start(line)
}

func (c *Controller) start(line *entry) error {
	if line.helper != nil {
		return nil
	}
	if err := c.lifetime.Err(); err != nil {
		return err
	}
	lineDir := filepath.Join(c.root, line.config.ID)
	if err := ensureDirectory(c.root); err != nil {
		return err
	}
	if err := ensureDirectory(lineDir); err != nil {
		return err
	}
	directory, controlURL := node.EnrolledNodeState(lineDir, line.config.ControlURL)
	if err := ensureDirectory(directory); err != nil {
		return err
	}
	listen, err := node.PersistedListenPort(directory)
	if err != nil {
		return err
	}
	server := &tsnet.Server{Dir: directory, Hostname: line.config.Hostname, ControlURL: controlURL,
		Port: listen, Logf: logger.Discard, UserLogf: logger.Discard}
	// Start with the stored profile. The supplied one-use key is submitted by Login after startup.
	local, err := server.LocalClient()
	if err != nil {
		return errors.Join(err, server.Close())
	}
	if line.config.Kind == "platform" {
		line.usageBoot = uuid.NewString()
	}
	line.helper = &node.Helper{Server: server, Local: local, AccountIPv6: true}
	return nil
}

func (c *Controller) request(line *entry, req node.Request) (node.Response, error) {
	ctx, cancel := context.WithTimeout(c.lifetime, 5*time.Second)
	defer cancel()
	return line.helper.HandleContext(ctx, req)
}

// NetworkChanged tells every running node that the default network changed, so it
// rebinds its sockets and reconnects to the control server and DERP without waiting for timeouts.
func (c *Controller) NetworkChanged() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, line := range c.lines {
		if line.helper == nil {
			continue
		}
		if monitor, ok := line.helper.Server.Sys().NetMon.GetOK(); ok {
			monitor.InjectEvent()
		}
		ctx, cancel := context.WithTimeout(c.lifetime, time.Second)
		_ = line.helper.Local.DebugAction(ctx, "rebind")
		_ = line.helper.Local.DebugAction(ctx, "restun")
		cancel()
	}
}

func (c *Controller) running(id string) (*entry, error) {
	line := c.lines[id]
	if line == nil || line.helper == nil {
		return nil, errors.New("账号线路尚未启动")
	}
	return line, nil
}

func (c *Controller) Login(id, authKey string) (kernel.NodeStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	line, err := c.running(id)
	if err != nil {
		return kernel.NodeStatus{}, err
	}
	ctx, cancel := context.WithTimeout(c.lifetime, 5*time.Second)
	defer cancel()
	if authKey == "" {
		status, err := line.helper.HandleContext(ctx, node.Request{Op: "status"})
		if err != nil {
			return kernel.NodeStatus{}, err
		}
		if status.State == ipn.Running.String() {
			status.AuthURL = ""
			return nodeStatus(line, status)
		}
		status, err = line.helper.HandleContext(ctx, node.Request{Op: "login"})
		if err != nil {
			return kernel.NodeStatus{}, err
		}
		return nodeStatus(line, status)
	}
	local := line.helper.Local
	before, err := local.StatusWithoutPeers(ctx)
	if err != nil {
		return kernel.NodeStatus{}, err
	}
	if before.BackendState != ipn.Running.String() {
		if err := local.Start(ctx, ipn.Options{AuthKey: authKey}); err != nil {
			return kernel.NodeStatus{}, err
		}
		// The Local API requires this trigger for a fresh node. The control
		// client uses the key already installed in Start to register directly.
		if !before.HaveNodeKey {
			if err := local.StartLoginInteractive(ctx); err != nil {
				return kernel.NodeStatus{}, err
			}
		}
	}
	status, err := line.helper.HandleContext(ctx, node.Request{Op: "status"})
	if err != nil {
		return kernel.NodeStatus{}, err
	}
	// An unfinished managed login can still have an earlier browser URL.
	status.AuthURL = ""
	return nodeStatus(line, status)
}

func (c *Controller) Status(id string) (kernel.NodeStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	line := c.lines[id]
	if line == nil || line.helper == nil {
		return kernel.NodeStatus{State: "Stopped"}, nil
	}
	status, err := c.request(line, node.Request{Op: "status"})
	if err != nil {
		return kernel.NodeStatus{}, err
	}
	if status.State == "Running" {
		peers, err := c.request(line, node.Request{Op: "peers"})
		if err != nil {
			return kernel.NodeStatus{}, err
		}
		status.Peers = peers.Peers
	}
	result, err := nodeStatus(line, status)
	if err != nil {
		return kernel.NodeStatus{}, err
	}
	if line.config.Kind != "platform" && result.AuthURL == "" &&
		(result.State == "NeedsLogin" || result.State == "Starting") {
		result.Problem = c.nodeProblem(line)
	} else if result.State == "Running" && c.nodeDisconnected(line) {
		result.Problem = kernel.NodeProblemDisconnected
	}
	return result, nil
}

func nodeStatus(line *entry, response node.Response) (kernel.NodeStatus, error) {
	authURL, err := wire.ValidTailnetAuthURL(response.AuthURL, line.config.ControlURL)
	if err != nil {
		return kernel.NodeStatus{}, err
	}
	return kernel.NodeStatus{State: response.State, IP: response.IP, AuthURL: authURL, Peers: len(response.Peers)}, nil
}

func (c *Controller) PeerOnline(id string, ip netip.Addr) (bool, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	line, err := c.running(id)
	if err != nil {
		return false, false, err
	}
	response, err := c.request(line, node.Request{Op: "lookup", Host: ip.String()})
	return response.PeerFound, response.PeerOnline, err
}

func (c *Controller) PeerPing(ctx context.Context, id string, ip netip.Addr) (kernel.PeerProbe, error) {
	c.mu.Lock()
	line := c.lines[id]
	var lc *local.Client
	if line != nil && line.helper != nil {
		lc = line.helper.Local
	}
	c.mu.Unlock()
	if lc == nil {
		return kernel.PeerProbe{}, errors.New("账号线路尚未启动")
	}
	if err := c.lifetime.Err(); err != nil {
		return kernel.PeerProbe{}, err
	}
	pingCtx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer cancel()
	stop := context.AfterFunc(c.lifetime, cancel)
	defer stop()
	result, err := lc.Ping(pingCtx, ip, tailcfg.PingDisco)
	if err != nil {
		return kernel.PeerProbe{}, err
	}
	if result == nil || result.Err != "" {
		return kernel.PeerProbe{}, nil
	}
	ms := int(math.Round(result.LatencySeconds * 1000))
	if ms < 1 {
		ms = 1
	}
	if ms > wire.MaxLineLatencyMs {
		ms = wire.MaxLineLatencyMs
	}
	direct := result.Endpoint != "" && result.DERPRegionID == 0 && result.PeerRelay == ""
	return kernel.PeerProbe{Reachable: true, Direct: direct, LatencyMs: ms}, nil
}

func (c *Controller) Share(port uint16, udp bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var failures []error
	for _, line := range c.lines {
		if line.helper == nil {
			continue
		}
		if port != 0 {
			status, err := c.request(line, node.Request{Op: "status"})
			if err != nil {
				failures = append(failures, err)
				continue
			}
			if status.State != "Running" {
				continue
			}
		}
		if _, err := c.request(line, node.Request{Op: "share", Port: port, UDP: udp}); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (c *Controller) Open(id string, ip netip.Addr, port uint16) (uint16, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	line, err := c.running(id)
	if err != nil {
		return 0, err
	}
	response, err := c.request(line, node.Request{Op: "open", Host: ip.String(), Port: port})
	if err != nil {
		return 0, err
	}
	c.forwards[response.Port] = id
	return response.Port, nil
}

func (c *Controller) ForwardPath(localPort uint16) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	id, exists := c.forwards[localPort]
	if !exists {
		return "", nil
	}
	line, err := c.running(id)
	if err != nil {
		return "", err
	}
	response, err := c.request(line, node.Request{Op: "status"})
	if err != nil {
		return "", err
	}
	switch response.BridgeRoutes[localPort].Path {
	case "direct":
		return "p2p", nil
	case "derp":
		return "derp", nil
	default:
		return "", nil
	}
}

func (c *Controller) Close(localPort uint16) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	id, ok := c.forwards[localPort]
	if !ok {
		return nil
	}
	line, err := c.running(id)
	if err != nil {
		return err
	}
	if _, err := c.request(line, node.Request{Op: "close", Port: localPort}); err != nil {
		return err
	}
	delete(c.forwards, localPort)
	return nil
}

func (c *Controller) Stop(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stop(id)
}

func (c *Controller) stop(id string) error {
	line := c.lines[id]
	if line == nil || line.helper == nil {
		return nil
	}
	line.helper.CloseRoutes()
	if err := line.helper.Server.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		return err
	}
	line.helper = nil
	c.forgetForwards(id)
	return nil
}

func (c *Controller) forgetForwards(id string) {
	for port, owner := range c.forwards {
		if owner == id {
			delete(c.forwards, port)
		}
	}
}

func (c *Controller) Logout(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	line := c.lines[id]
	if line == nil {
		return nil
	}
	if err := c.start(line); err != nil {
		return err
	}
	_, err := c.request(line, node.Request{Op: "logout"})
	if err == nil {
		c.forgetForwards(id)
	}
	return err
}

func (c *Controller) Remove(id string) error {
	if !wire.ValidLineID(id) || !filepath.IsAbs(c.root) {
		return kernel.ErrInvalid
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.stop(id); err != nil {
		return err
	}
	info, err := os.Lstat(c.root)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil && !info.IsDir() {
		return errors.New("账号线路目录无效")
	}
	if err := os.RemoveAll(filepath.Join(c.root, id)); err != nil {
		return err
	}
	delete(c.lines, id)
	return nil
}

func (c *Controller) StopAll() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var failures []error
	for id := range c.lines {
		if err := c.stop(id); err != nil {
			failures = append(failures, err)
		} else {
			delete(c.lines, id)
		}
	}
	return errors.Join(failures...)
}

func ensureDirectory(path string) error {
	if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("账号线路目录无效")
	}
	return nil
}
