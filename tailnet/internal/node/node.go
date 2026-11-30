package node

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/net/tsaddr"
	"tailscale.com/tsnet"
	"tailscale.com/util/dnsname"
)

type Request struct {
	ID      int    `json:"id"`
	Op      string `json:"op"`
	Port    uint16 `json:"port"`
	Host    string `json:"host"`
	UDP     bool   `json:"udp"`
	AuthKey string `json:"authKey,omitempty"`
}

type PeerSummary struct {
	IP       string `json:"ip"`
	HostName string `json:"hostName"`
	Online   bool   `json:"online"`
	Path     string `json:"path,omitempty"`
	Relay    string `json:"relay,omitempty"`
}

type Response struct {
	ID           int                  `json:"id"`
	State        string               `json:"state,omitempty"`
	IP           string               `json:"ip,omitempty"`
	AuthURL      string               `json:"authURL,omitempty"`
	Port         uint16               `json:"port,omitempty"`
	Error        string               `json:"error,omitempty"`
	UDP          bool                 `json:"udp,omitempty"`
	PeerPath     string               `json:"peerPath,omitempty"`
	PeerRelay    string               `json:"peerRelay,omitempty"`
	PeerFound    bool                 `json:"peerFound,omitempty"`
	PeerOnline   bool                 `json:"peerOnline,omitempty"`
	PeerHostName string               `json:"peerHostName,omitempty"`
	SelfMatch    bool                 `json:"selfMatch,omitempty"`
	BridgeRoutes map[uint16]PeerRoute `json:"bridgeRoutes,omitempty"`
	Peers        []PeerSummary        `json:"peers,omitempty"`
}

type PeerRoute struct {
	Path  string `json:"path"`
	Relay string `json:"relay,omitempty"`
}

type OutboundRoute struct {
	Bridge *Bridge
	Target netip.Addr
}

type Helper struct {
	mu           sync.Mutex
	Server       *tsnet.Server
	PortStateDir string
	Local        *local.Client
	SharedTCP    *Bridge
	SharedUDP    *Bridge
	Port         uint16
	BoundIP      string
	Outbound     map[uint16]OutboundRoute
	LastPeerIP   netip.Addr
	LastPeerPort uint16
	AccountIPv6  bool
}

func NormalizedControlURL(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	invalid := errors.New("control URL must use HTTPS (or loopback HTTP for testing) without credentials, query, or fragment")
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.ForceQuery || parsed.RawQuery != "" || strings.Contains(value, "#") {
		return "", invalid
	}
	_, authorityAndPath, _ := strings.Cut(value, "://")
	_, rawPath, _ := strings.Cut(authorityAndPath, "/")
	if strings.ContainsFunc(rawPath, func(c rune) bool {
		alphanumeric := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		return !alphanumeric && !strings.ContainsRune("/-._~!$&'()*+,;=:@%", c)
	}) {
		return "", invalid
	}
	host := parsed.Hostname()
	loopback := host == "127.0.0.1" || strings.EqualFold(host, "localhost")
	if parsed.Scheme != "https" && (parsed.Scheme != "http" || !loopback) {
		return "", invalid
	}
	host = strings.ToLower(host)
	canonicalHost := host
	if strings.HasPrefix(parsed.Host, "[") {
		ip, err := netip.ParseAddr(host)
		if err != nil || !ip.Is6() || ip.Zone() != "" {
			return "", invalid
		}
		host = ip.String()
		canonicalHost = "[" + host + "]"
	} else {
		domain := strings.TrimSuffix(host, ".")
		numeric := strings.Trim(domain, "0123456789.") == ""
		if numeric {
			if ip, err := netip.ParseAddr(domain); err != nil || !ip.Is4() {
				return "", invalid
			}
		}
		if dnsname.ValidHostname(host) != nil {
			return "", invalid
		}
	}
	if port := parsed.Port(); port != "" || strings.HasSuffix(parsed.Host, ":") {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return "", invalid
		}
		if !(parsed.Scheme == "https" && n == 443 || parsed.Scheme == "http" && n == 80) {
			canonicalHost = net.JoinHostPort(host, strconv.FormatUint(n, 10))
		}
	}
	parsed.Host = canonicalHost
	return strings.TrimRight(parsed.String(), "/"), nil
}

func ValidAuthURL(raw, controlURL string) (string, error) {
	const invalidMsg = "Tailscale 返回的网页登录地址不属于当前控制服务器"
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	for i := 0; i < len(raw); i++ {
		b := raw[i]
		if b <= 0x20 || b >= 0x7F || b == '\\' {
			return "", errors.New(invalidMsg)
		}
	}
	withoutFrag, _, _ := strings.Cut(raw, "#")
	parsed, err := url.Parse(withoutFrag)
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return "", errors.New(invalidMsg)
	}
	authHost := strings.ToLower(parsed.Hostname())
	authPort := parsed.Port()
	if authPort == "" {
		if parsed.Scheme == "https" {
			authPort = "443"
		} else if parsed.Scheme == "http" {
			authPort = "80"
		}
	}
	if strings.TrimSpace(controlURL) == "" {
		if parsed.Scheme == "https" && authPort == "443" &&
			(authHost == "login.tailscale.com" || authHost == "controlplane.tailscale.com") {
			return raw, nil
		}
		return "", errors.New(invalidMsg)
	}
	norm, err := NormalizedControlURL(controlURL)
	if err != nil {
		return "", errors.New(invalidMsg)
	}
	ctrl, err := url.Parse(norm)
	if err != nil {
		return "", errors.New(invalidMsg)
	}
	ctrlHost := strings.ToLower(ctrl.Hostname())
	ctrlPort := ctrl.Port()
	if ctrlPort == "" {
		if ctrl.Scheme == "https" {
			ctrlPort = "443"
		} else if ctrl.Scheme == "http" {
			ctrlPort = "80"
		}
	}
	if parsed.Scheme == ctrl.Scheme && authHost == ctrlHost && authPort == ctrlPort {
		return raw, nil
	}
	return "", errors.New(invalidMsg)
}

func NodeStateDir(stateDir, controlURL string) string {
	if controlURL == "" {
		return stateDir
	}
	return filepath.Join(stateDir, fmt.Sprintf("control-%x", sha256.Sum256([]byte(controlURL))))
}

func EnrolledNodeState(stateDir, controlURL string) (string, string) {
	nodeDir := NodeStateDir(stateDir, controlURL)
	if controlURL == "" {
		return nodeDir, controlURL
	}
	if _, err := os.Lstat(nodeDir); !errors.Is(err, os.ErrNotExist) {
		return nodeDir, controlURL
	}
	entries, _ := os.ReadDir(stateDir)
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "control-") || len(entry.Name()) != len("control-")+sha256.Size*2 {
			continue
		}
		priorDir := filepath.Join(stateDir, entry.Name())
		path := filepath.Join(priorDir, "tailscaled.state")
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var state struct {
			Profiles []byte `json:"_profiles"`
		}
		var profiles map[ipn.ProfileID]ipn.LoginProfile
		if json.Unmarshal(data, &state) != nil || json.Unmarshal(state.Profiles, &profiles) != nil {
			continue
		}
		for _, profile := range profiles {
			legacy := profile.ControlURL
			if strings.TrimRight(legacy, "/") == controlURL && NodeStateDir(stateDir, legacy) == priorDir {
				return priorDir, legacy
			}
		}
	}
	return nodeDir, controlURL
}

var listenPortMu sync.Mutex

func PersistedListenPort(stateDir string) (uint16, error) {
	listenPortMu.Lock()
	defer listenPortMu.Unlock()
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return 0, err
	}
	path := filepath.Join(stateDir, "wg-port")
	for {
		port, err := ReadListenPort(path)
		replace := err == nil
		if replace {
			probe, err := net.ListenUDP("udp", &net.UDPAddr{Port: int(port)})
			if err == nil {
				return port, probe.Close()
			}
			const winsockAddressInUse = syscall.Errno(10048)
			if !errors.Is(err, syscall.EADDRINUSE) && !(runtime.GOOS == "windows" && errors.Is(err, winsockAddressInUse)) {
				return 0, err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return 0, err
		}
		udp, err := net.ListenUDP("udp", nil)
		if err != nil {
			return 0, err
		}
		port = uint16(udp.LocalAddr().(*net.UDPAddr).Port)
		err = udp.Close()
		if err != nil {
			return 0, err
		}
		if port < 1024 {
			return 0, errors.New("automatic UDP port is outside the unprivileged range")
		}
		if err := WriteListenPort(path, port, replace); err != nil {
			if !replace && errors.Is(err, os.ErrExist) {
				continue
			}
			return 0, err
		}
		return port, nil
	}
}

func WriteListenPort(path string, port uint16, replace bool) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".wg-port-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = fmt.Fprintln(file, port); err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if replace {
		return os.Rename(file.Name(), path)
	}
	return os.Link(file.Name(), path)
}

func ReadListenPort(path string) (uint16, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	invalid := errors.New("invalid wg-port file")
	if !info.Mode().IsRegular() || info.Size() > 32 {
		return 0, invalid
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	port, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 16)
	if err != nil || port < 1024 {
		return 0, invalid
	}
	return uint16(port), nil
}

func Serve(in io.Reader, out io.Writer, handle func(Request) (Response, error)) {
	input := bufio.NewScanner(in)
	encoder := json.NewEncoder(out)
	for input.Scan() {
		var req Request
		var res Response
		err := json.Unmarshal(input.Bytes(), &req)
		if err == nil && req.ID > 0 {
			res, err = handle(req)
		} else {
			err = errors.New("请求格式无效")
		}
		res.ID = req.ID
		if err != nil {
			res.Error = err.Error()
		}
		if encoder.Encode(res) != nil {
			return
		}
	}
}

func (h *Helper) Handle(req Request) (Response, error) {
	return h.HandleContext(context.Background(), req)
}

func (h *Helper) HandleContext(parent context.Context, req Request) (Response, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var res Response
	if err := parent.Err(); err != nil {
		return res, err
	}
	if h.Local == nil && req.Op != "lookup" {
		if h.Server.Port == 0 && h.PortStateDir != "" {
			port, err := PersistedListenPort(h.PortStateDir)
			if err != nil {
				return res, fmt.Errorf("无法保存 WireGuard UDP 端口：%w", err)
			}
			h.Server.Port = port
		}
		if req.Op == "login" && strings.TrimSpace(req.AuthKey) != "" {
			h.Server.AuthKey = strings.TrimSpace(req.AuthKey)
		}
		lc, err := h.Server.LocalClient()
		if err != nil {
			return res, fmt.Errorf("无法启动 Tailscale 节点：%w", err)
		}
		h.Local = lc
	}
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	switch req.Op {
	case "lookup":
		return h.lookup(ctx, req)
	case "status":
		return h.status(ctx)
	case "peers":
		return h.peers(ctx)
	case "login":
		if strings.TrimSpace(req.AuthKey) != "" {
			if err := h.Local.Start(ctx, ipn.Options{AuthKey: strings.TrimSpace(req.AuthKey)}); err != nil {
				return res, fmt.Errorf("无法使用预授权密钥登录：%w", err)
			}
		} else {
			if err := h.Local.StartLoginInteractive(ctx); err != nil {
				return res, fmt.Errorf("无法开始 Tailscale 登录：%w", err)
			}
		}
		return h.status(ctx)
	case "logout":
		h.closeRoutesLocked()
		if err := h.Local.Logout(ctx); err != nil {
			return res, fmt.Errorf("无法退出 Tailscale：%w", err)
		}
		return h.status(ctx)
	case "close":
		if route, ok := h.Outbound[req.Port]; ok {
			route.Bridge.Close()
			delete(h.Outbound, req.Port)
			if req.Port == h.LastPeerPort {
				h.LastPeerIP, h.LastPeerPort = netip.Addr{}, 0
			}
		}
		return res, nil
	case "share":
		err := h.Share(ctx, req.Port, req.UDP)
		return Response{Port: h.Port, UDP: h.SharedUDP != nil}, err
	case "open":
		port, err := h.open(ctx, req.Host, req.Port)
		res.Port = port
		return res, err
	default:
		return res, errors.New("不支持的 Tailscale 请求")
	}
}

func (h *Helper) lookup(ctx context.Context, req Request) (Response, error) {
	res := Response{ID: req.ID}
	ip, err := netip.ParseAddr(req.Host)
	if err != nil || !h.validPeerIP(ip) {
		if h.AccountIPv6 {
			return res, errors.New("请输入有效的 Tailscale 地址")
		}
		return res, errors.New("请输入有效的 Tailscale IPv4 地址（100.64.0.0/10）")
	}
	if h.Local == nil {
		res.State = ipn.Stopped.String()
		return res, nil
	}
	st, err := h.Local.Status(ctx)
	if err != nil {
		return res, fmt.Errorf("无法读取 Tailscale 设备：%w", err)
	}
	res.State = st.BackendState
	if res.State != ipn.Running.String() {
		return res, nil
	}
	if st.Self != nil && slices.Contains(st.Self.TailscaleIPs, ip) {
		res.SelfMatch = true
	} else if peer := networkPeer(st, ip); peer != nil {
		route := routeSummary(peer)
		res.PeerFound, res.PeerOnline, res.PeerHostName = true, peer.Online, peer.HostName
		res.PeerPath, res.PeerRelay = route.Path, route.Relay
	}
	return res, nil
}

func (h *Helper) peers(ctx context.Context) (Response, error) {
	st, err := h.Local.Status(ctx)
	if err != nil {
		return Response{}, fmt.Errorf("无法读取 Tailscale 设备列表：%w", err)
	}
	res := Response{State: st.BackendState, AuthURL: st.AuthURL}
	res.IP = h.preferredAddress(st.TailscaleIPs, false)
	var list []PeerSummary
	for _, peer := range st.Peer {
		if peer == nil || !peer.InNetworkMap {
			continue
		}
		address := h.preferredAddress(peer.TailscaleIPs, true)
		if address == "" {
			continue
		}
		route := routeSummary(peer)
		list = append(list, PeerSummary{
			IP:       address,
			HostName: peer.HostName,
			Online:   peer.Online,
			Path:     route.Path,
			Relay:    route.Relay,
		})
	}
	slices.SortFunc(list, func(a, b PeerSummary) int {
		if a.Online != b.Online {
			if a.Online {
				return -1
			}
			return 1
		}
		return strings.Compare(a.HostName, b.HostName)
	})
	res.Peers = list
	return res, nil
}

func (h *Helper) status(ctx context.Context) (Response, error) {
	readStatus := h.Local.StatusWithoutPeers
	if h.SharedTCP != nil || len(h.Outbound) > 0 {
		readStatus = h.Local.Status
	}
	st, err := readStatus(ctx)
	if err != nil {
		return Response{}, fmt.Errorf("无法读取 Tailscale 状态：%w", err)
	}
	res := Response{State: st.BackendState, AuthURL: st.AuthURL}
	res.IP = h.preferredAddress(st.TailscaleIPs, false)
	if h.SharedTCP != nil && (res.State != ipn.Running.String() || res.IP != h.BoundIP) {
		h.StopSharing()
	}
	if res.State == ipn.Running.String() && (h.SharedTCP != nil || len(h.Outbound) > 0) {
		if peer := statusPeer(st, h.LastPeerIP); peer != nil {
			if peer.CurAddr != "" {
				res.PeerPath, res.PeerRelay = "direct", peer.Relay
			} else if peer.Active || peer.InMagicSock || peer.Relay != "" {
				res.PeerPath, res.PeerRelay = "derp", peer.Relay
			}
		}
		res.BridgeRoutes = outboundPeerRoutes(st, h.Outbound, h.AccountIPv6)
	}
	res.Port, res.UDP = h.Port, h.SharedUDP != nil
	return res, nil
}

func OutboundPeerRoutes(st *ipnstate.Status, outbound map[uint16]OutboundRoute) map[uint16]PeerRoute {
	return outboundPeerRoutes(st, outbound, false)
}

func outboundPeerRoutes(st *ipnstate.Status, outbound map[uint16]OutboundRoute, includeIPv6 bool) map[uint16]PeerRoute {
	if len(outbound) == 0 {
		return nil
	}
	routes := make(map[netip.Addr]PeerRoute)
	for _, peer := range st.Peer {
		route := routeSummary(peer)
		if route.Path == "" {
			continue
		}
		for _, ip := range peer.TailscaleIPs {
			if ip.Is4() || includeIPv6 && ip.Is6() {
				routes[ip.Unmap()] = route
			}
		}
	}
	known := make(map[uint16]PeerRoute)
	for port, outbound := range outbound {
		if route, ok := routes[outbound.Target]; ok {
			known[port] = route
		}
	}
	return known
}

func routeSummary(peer *ipnstate.PeerStatus) PeerRoute {
	if peer == nil || !peer.InNetworkMap || !peer.InMagicSock || !peer.Active || peer.PeerRelay != "" {
		return PeerRoute{}
	}
	if peer.CurAddr != "" {
		return PeerRoute{Path: "direct"}
	}
	if peer.Relay != "" {
		return PeerRoute{Path: "derp", Relay: peer.Relay}
	}
	return PeerRoute{}
}

func networkPeer(st *ipnstate.Status, target netip.Addr) *ipnstate.PeerStatus {
	for _, peer := range st.Peer {
		if peer != nil && peer.InNetworkMap && slices.Contains(peer.TailscaleIPs, target) {
			return peer
		}
	}
	return nil
}

func statusPeer(st *ipnstate.Status, target netip.Addr) *ipnstate.PeerStatus {
	var active *ipnstate.PeerStatus
	for _, peer := range st.Peer {
		if peer == nil {
			continue
		}
		if target.IsValid() && peer.InNetworkMap && slices.Contains(peer.TailscaleIPs, target) {
			return peer
		}
		if active == nil && peer.Active {
			active = peer
		}
	}
	return active
}

func (h *Helper) StopSharing() {
	h.stopUDP()
	if h.SharedTCP != nil {
		h.SharedTCP.Close()
		h.SharedTCP, h.Port, h.BoundIP = nil, 0, ""
	}
}

func (h *Helper) stopUDP() {
	if h.SharedUDP != nil {
		h.SharedUDP.Close()
		h.SharedUDP = nil
	}
}

func (h *Helper) CloseRoutes() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closeRoutesLocked()
}

func (h *Helper) closeRoutesLocked() {
	h.StopSharing()
	h.LastPeerIP, h.LastPeerPort = netip.Addr{}, 0
	for port, route := range h.Outbound {
		if route.Bridge != nil {
			route.Bridge.Close()
		}
		delete(h.Outbound, port)
	}
}

func (h *Helper) Share(ctx context.Context, port uint16, udp bool) error {
	if port != h.Port {
		h.StopSharing()
	}
	if port == 0 {
		return nil
	}
	p := strconv.Itoa(int(port))
	dest := net.JoinHostPort("127.0.0.1", p)
	var dialer net.Dialer
	dial := func(ctx context.Context, network string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, dest)
	}
	if h.SharedTCP == nil {
		st, err := h.status(ctx)
		if err != nil {
			return err
		}
		if st.State != ipn.Running.String() || st.IP == "" {
			return errors.New("Tailscale 节点尚未联网")
		}
		listener, err := h.Server.Listen(addressFamily("tcp", st.IP), net.JoinHostPort(st.IP, p))
		if err != nil {
			return fmt.Errorf("无法共享 Tailscale TCP 端口：%w", err)
		}
		h.SharedTCP = StartBridge(listener, nil, dial)
		h.Port, h.BoundIP = port, st.IP
	}
	if !udp {
		h.stopUDP()
	} else if h.SharedUDP == nil {
		listener, err := h.Server.ListenPacket(addressFamily("udp", h.BoundIP), net.JoinHostPort(h.BoundIP, p))
		if err != nil {
			return fmt.Errorf("无法共享 Tailscale UDP 端口：%w", err)
		}
		h.SharedUDP = StartBridge(nil, listener, dial)
	}
	return nil
}

func (h *Helper) open(ctx context.Context, host string, port uint16) (uint16, error) {
	ip, err := netip.ParseAddr(host)
	if err != nil || !h.validPeerIP(ip) || port == 0 {
		if h.AccountIPv6 {
			return 0, errors.New("请输入对端的 Tailscale 地址与共享端口")
		}
		return 0, errors.New("请输入对端的 Tailscale IPv4 地址与共享端口")
	}
	if len(h.Outbound) >= 64 {
		return 0, errors.New("Tailscale 连接数已达上限")
	}
	st, err := h.Local.Status(ctx)
	if err != nil {
		return 0, fmt.Errorf("无法读取 Tailscale 设备：%w", err)
	}
	if st.BackendState != ipn.Running.String() {
		return 0, errors.New("Tailscale 节点尚未联网")
	}
	if networkPeer(st, ip) == nil {
		return 0, errors.New("当前 tailnet 中未找到该 Tailscale 地址，请检查设备登录与访问规则")
	}
	target := netip.AddrPortFrom(ip, port)
	dialer := h.Server.Sys().Dialer.Get()
	tcp, udp, bound, err := ListenLoopback()
	if err != nil {
		return 0, err
	}
	b := StartBridge(tcp, udp, func(ctx context.Context, network string) (net.Conn, error) {
		if network == "tcp" {
			return dialer.NetstackDialTCP(ctx, target)
		}
		return dialer.NetstackDialUDP(ctx, target)
	})
	if h.Outbound == nil {
		h.Outbound = make(map[uint16]OutboundRoute)
	}
	h.Outbound[bound] = OutboundRoute{Bridge: b, Target: ip}
	h.LastPeerIP, h.LastPeerPort = ip, bound
	return bound, nil
}

func (h *Helper) validPeerIP(ip netip.Addr) bool {
	return ip.Zone() == "" && (tsaddr.IsTailscaleIPv4(ip) || h.AccountIPv6 && tsaddr.IsTailscaleIP(ip))
}

func (h *Helper) preferredAddress(addresses []netip.Addr, peer bool) string {
	for _, ip := range addresses {
		if ip.Is4() && (!peer || h.validPeerIP(ip)) {
			return ip.String()
		}
	}
	if h.AccountIPv6 {
		for _, ip := range addresses {
			if h.validPeerIP(ip) {
				return ip.String()
			}
		}
	}
	return ""
}

func addressFamily(network, ip string) string {
	if strings.Contains(ip, ":") {
		return network + "6"
	}
	return network + "4"
}
