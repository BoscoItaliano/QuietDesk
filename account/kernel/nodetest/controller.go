// Package nodetest provides an in-memory node controller for account integration checks.
package nodetest

import (
	"errors"
	"net/netip"
	"slices"
	"sync"

	"quietdesk/account/kernel"
)

type Call struct {
	Operation string
	Line      string
	Origin    string
	Port      uint16
	UDP       bool
}

type Controller struct {
	mu          sync.Mutex
	calls       []Call
	config      map[string]kernel.LineConfig
	status      map[string]kernel.NodeStatus
	peers       map[netip.Addr]bool
	failures    map[string]error
	forwards    map[uint16]string
	nextPort    uint16
	loginStatus kernel.NodeStatus
}

func New(loginIP string) *Controller {
	return &Controller{config: map[string]kernel.LineConfig{}, status: map[string]kernel.NodeStatus{}, peers: map[netip.Addr]bool{},
		failures: map[string]error{}, forwards: map[uint16]string{}, nextPort: 25000, loginStatus: kernel.NodeStatus{State: "Running", IP: loginIP}}
}

func (n *Controller) Calls() []Call {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.calls)
}

func (n *Controller) SetStatus(line string, status kernel.NodeStatus) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.status[line] = status
}

func (n *Controller) SetPeer(ip netip.Addr, online bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.peers[ip] = online
}

func (n *Controller) Fail(operation string, err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.failures[operation] = err
}

// NetworkChanged records that the kernel asked the running nodes to rebind.
func (n *Controller) NetworkChanged() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.calls = append(n.calls, Call{Operation: "networkChanged"})
}

func (n *Controller) record(call Call) error {
	n.calls = append(n.calls, call)
	return n.failures[call.Operation]
}

func (n *Controller) Ensure(config kernel.LineConfig) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.record(Call{Operation: "ensure", Line: config.ID, Origin: config.ControlURL}); err != nil {
		return err
	}
	n.config[config.ID] = config
	if n.status[config.ID].State == "" {
		n.status[config.ID] = kernel.NodeStatus{State: "NeedsLogin"}
	}
	return nil
}
func (n *Controller) Login(line, key string) (kernel.NodeStatus, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.record(Call{Operation: "login", Line: line, Origin: n.config[line].ControlURL}); err != nil {
		return kernel.NodeStatus{}, err
	}
	if key == "" || n.config[line].ID == "" {
		return kernel.NodeStatus{}, errors.New("missing fixture parameters")
	}
	n.status[line] = n.loginStatus
	return n.loginStatus, nil
}
func (n *Controller) Status(line string) (kernel.NodeStatus, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.status[line], n.failures["status"]
}
func (n *Controller) PeerOnline(_ string, ip netip.Addr) (bool, bool, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	state, found := n.peers[ip]
	return found, state, n.failures["peer"]
}
func (n *Controller) Share(port uint16, udp bool) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.record(Call{Operation: "share", Port: port, UDP: udp})
}
func (n *Controller) Open(line string, _ netip.Addr, port uint16) (uint16, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.record(Call{Operation: "open", Line: line, Port: port}); err != nil {
		return 0, err
	}
	local := n.nextPort
	n.nextPort++
	n.forwards[local] = line
	return local, nil
}
func (n *Controller) Close(port uint16) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.record(Call{Operation: "close", Port: port}); err != nil {
		return err
	}
	delete(n.forwards, port)
	return nil
}
func (n *Controller) forget(line string) {
	for port, owner := range n.forwards {
		if owner == line {
			delete(n.forwards, port)
		}
	}
	delete(n.config, line)
}
func (n *Controller) Stop(line string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.record(Call{Operation: "stop", Line: line}); err != nil {
		return err
	}
	n.forget(line)
	return nil
}
func (n *Controller) Logout(line string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.record(Call{Operation: "logout", Line: line}); err != nil {
		return err
	}
	delete(n.status, line)
	return nil
}
func (n *Controller) Remove(line string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.record(Call{Operation: "remove", Line: line}); err != nil {
		return err
	}
	n.forget(line)
	delete(n.status, line)
	return nil
}
func (n *Controller) StopAll() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.record(Call{Operation: "stopAll"}); err != nil {
		return err
	}
	clear(n.config)
	clear(n.forwards)
	return nil
}

var _ kernel.NodeController = (*Controller)(nil)
