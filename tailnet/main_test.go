package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"tailscale.com/client/local"
	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/types/key"
)

func TestOutboundPeerRoutesRequireTheBridgedActivePeer(t *testing.T) {
	status := &ipnstate.Status{Peer: make(map[key.NodePublic]*ipnstate.PeerStatus)}
	outbound := make(map[uint16]outboundRoute)
	add := func(address string, port uint16, peer ipnstate.PeerStatus) {
		ip := netip.MustParseAddr(address)
		peer.TailscaleIPs = []netip.Addr{ip}
		peer.InNetworkMap = true
		peer.InMagicSock = true
		status.Peer[key.NewNode().Public()] = &peer
		outbound[port] = outboundRoute{Target: ip}
	}
	add("100.100.0.1", 34001, ipnstate.PeerStatus{Active: true, CurAddr: "192.0.2.1:41641", Relay: "home"})
	add("100.100.0.2", 34002, ipnstate.PeerStatus{Active: true, Relay: "test"})
	add("100.100.0.3", 34003, ipnstate.PeerStatus{Relay: "unused"})
	add("100.100.0.4", 34004, ipnstate.PeerStatus{Active: true, Relay: "home", PeerRelay: "192.0.2.9:41641:vni:1"})
	add("100.100.0.5", 34005, ipnstate.PeerStatus{Active: true})
	outbound[34006] = outboundRoute{Target: netip.MustParseAddr("100.100.0.6")}
	got := outboundPeerRoutes(status, outbound)
	if len(got) != 2 || got[34001] != (peerRoute{Path: "direct"}) || got[34002] != (peerRoute{Path: "derp", Relay: "test"}) {
		t.Fatalf("route attribution included an inactive, unsupported, or unrelated peer: %+v", got)
	}
	delete(outbound, 34002)
	if got := outboundPeerRoutes(status, outbound); len(got) != 1 {
		t.Fatalf("a closed bridge remains in status: %+v", got)
	}
}

func TestNormalizedControlURL(t *testing.T) {
	for _, value := range []string{"", "https://headscale.example", "https://headscale.example:8443/tailnet",
		"https://192.0.2.1", "https://[2001:db8::1]:8443", "http://127.0.0.1:8080", "http://localhost:8080"} {
		if got, err := normalizedControlURL("  " + value + "  "); err != nil || got != value {
			t.Errorf("normalize %q: got %q, %v", value, got, err)
		}
	}
	for value, want := range map[string]string{
		" HTTPS://Headscale.Example:0443/// ":       "https://headscale.example",
		"https://Headscale.Example:8443/tailnet///": "https://headscale.example:8443/tailnet",
		"https://headscale.example/tailnet%2F///":   "https://headscale.example/tailnet%2F",
		"HTTP://LOCALHOST:80///":                    "http://localhost",
	} {
		if got, err := normalizedControlURL(value); err != nil || got != want {
			t.Errorf("normalize %q: got %q, %v, want %q", value, got, err, want)
		}
	}
	for _, value := range []string{"headscale.example", "https:///headscale", "http://headscale.example", "http://127.0.0.2",
		"https://user:pass@headscale.example", "https://headscale.example/path?flag", "https://headscale.example/#", "https://headscale.example?",
		"https://headscale.example:0", "https://headscale.example:65536", "https://headscale.example:", "https://head_scale.example",
		"https://headscale.example/raw space", "https://headscale.example/控制", "https://headscale.example/[control]", "https://headscale.example/%bad%2",
		"https://2001:db8::1", "https://[192.0.2.1]", "https://[fe80::1%25en0]", "https://127.1", "https://127.0.0.001"} {
		if got, err := normalizedControlURL(value); err == nil {
			t.Errorf("accepted %q as %q", value, got)
		}
	}
}

func TestNormalizedControlKeepsLegacyEnrollment(t *testing.T) {
	base := t.TempDir()
	legacyURL := "https://headscale.example/tailnet///"
	legacyDir := nodeStateDir(base, legacyURL)
	if err := os.Mkdir(legacyDir, 0700); err != nil {
		t.Fatal(err)
	}
	profiles, err := json.Marshal(map[ipn.ProfileID]ipn.LoginProfile{"legacy": {ControlURL: legacyURL}})
	if err != nil {
		t.Fatal(err)
	}
	state, err := json.Marshal(map[ipn.StateKey][]byte{ipn.KnownProfilesStateKey: profiles})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "tailscaled.state"), state, 0600); err != nil {
		t.Fatal(err)
	}
	const normalized = "https://headscale.example/tailnet"
	if dir, url := enrolledNodeState(base, normalized); dir != legacyDir || url != legacyURL {
		t.Fatalf("legacy state not selected: %q, %q", dir, url)
	}
	const unrelated = "https://headscale.example/other"
	if dir, url := enrolledNodeState(base, unrelated); dir != nodeStateDir(base, unrelated) || url != unrelated {
		t.Fatalf("unrelated enrollment selected: %q, %q", dir, url)
	}
}

func TestNodesPersistIsolatedPortsAndReplaceOccupiedPort(t *testing.T) {
	base := t.TempDir()
	official := nodeStateDir(base, "")
	custom := nodeStateDir(base, "https://hs.example.com")
	other := nodeStateDir(base, "https://other.example.com")
	occupied, err := net.ListenUDP("udp", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	oldPort := uint16(occupied.LocalAddr().(*net.UDPAddr).Port)
	for _, dir := range []string{official, custom, other} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := writeListenPort(filepath.Join(dir, "wg-port"), oldPort, false); err != nil {
			t.Fatal(err)
		}
	}
	used := map[uint16]bool{oldPort: true}
	for _, dir := range []string{official, custom} {
		got, err := persistedListenPort(dir)
		if err != nil || got < 1024 || used[got] {
			t.Fatalf("occupied UDP port was not replaced in %s: %d, %v", dir, got, err)
		}
		if onDisk, err := readListenPort(filepath.Join(dir, "wg-port")); err != nil || got != onDisk {
			t.Fatalf("replacement was not persisted: %d, %v, want %d", onDisk, err, got)
		}
		if reused, err := persistedListenPort(dir); err != nil || reused != got {
			t.Fatalf("available port was not reused: %d, %v, want %d", reused, err, got)
		}
		bound, err := net.ListenUDP("udp", &net.UDPAddr{Port: int(got)})
		if err != nil {
			t.Fatal(err)
		}
		defer bound.Close()
		used[got] = true
	}
	if got, err := readListenPort(filepath.Join(other, "wg-port")); err != nil || got != oldPort {
		t.Fatalf("replacing a port changed another control server's file: %d, %v", got, err)
	}
}

func TestControlStatePreservesSeparateEnrollments(t *testing.T) {
	base := t.TempDir()
	if got := nodeStateDir(base, ""); got != base {
		t.Fatalf("official state moved to %s", got)
	}
	stateFor := func(value string) string {
		t.Helper()
		control, err := normalizedControlURL(value)
		if err != nil {
			t.Fatal(err)
		}
		return nodeStateDir(base, control)
	}
	custom := stateFor("https://headscale.example")
	if filepath.Dir(custom) != base || custom == stateFor("https://other.example") || custom == stateFor("https://headscale.example/other") {
		t.Fatal("custom control services must have separate private state directories")
	}
	if equivalent := stateFor("https://Headscale.Example:443/"); equivalent != custom {
		t.Fatalf("equivalent control URL selected a different state directory: %s", equivalent)
	}
}

func TestPersistedListenPort(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	type result struct {
		port uint16
		err  error
	}
	results := make(chan result, 4)
	for range cap(results) {
		go func() {
			port, err := persistedListenPort(dir)
			results <- result{port, err}
		}()
	}
	first := <-results
	if first.err != nil || first.port < 1024 {
		t.Fatalf("failed to create a high UDP port: %v", first)
	}
	for range cap(results) - 1 {
		if got := <-results; got != first {
			t.Errorf("concurrent start chose %v, want %v", got, first)
		}
	}
	if reopened, err := persistedListenPort(dir); err != nil || reopened != first.port {
		t.Fatalf("reopened state used port %d, %v", reopened, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "wg-port"), []byte("65536\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := persistedListenPort(dir); err == nil {
		t.Fatal("accepted an out-of-range persisted port")
	}
}

type lookupStatusTransport func(*http.Request) (*http.Response, error)

func (f lookupStatusTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestLookupResponse(t *testing.T) {
	peer := func(ip string, online bool, name string) *ipnstate.PeerStatus {
		return &ipnstate.PeerStatus{
			TailscaleIPs: []netip.Addr{netip.MustParseAddr(ip)}, InNetworkMap: true, HostName: name, Online: online,
		}
	}
	self := peer("100.64.0.1", true, "self")
	direct := peer("100.64.0.2", true, "direct-peer")
	direct.InMagicSock, direct.Active, direct.CurAddr = true, true, "192.0.2.1:41641"
	relay := peer("100.64.0.3", true, "relay-peer")
	relay.InMagicSock, relay.Active, relay.Relay = true, true, "test"
	offline := peer("100.64.0.4", false, "offline-peer")
	offline.Relay = "unused"
	unmapped := peer("100.64.0.5", true, "unmapped-peer")
	unmapped.InNetworkMap = false
	status := &ipnstate.Status{
		BackendState: "Running", Self: self, AuthURL: "https://login.example.com/unused",
		Peer: map[key.NodePublic]*ipnstate.PeerStatus{
			key.NewNode().Public(): self, key.NewNode().Public(): direct, key.NewNode().Public(): relay,
			key.NewNode().Public(): offline, key.NewNode().Public(): unmapped, key.NewNode().Public(): nil,
		},
	}

	for _, test := range []struct {
		name, address, backend, want string
	}{
		{"invalid syntax", "x", "", `{"id":81,"error":"请输入有效的 Tailscale IPv4 地址（100.64.0.0/10）"}`},
		{"non-tailnet IPv4", "100.63.1.2", "", `{"id":81,"error":"请输入有效的 Tailscale IPv4 地址（100.64.0.0/10）"}`},
		{"IPv6", "fd7a:115c:a1e0::1", "", `{"id":81,"error":"请输入有效的 Tailscale IPv4 地址（100.64.0.0/10）"}`},
		{"unstarted", "100.64.0.1", "", `{"id":81,"state":"Stopped"}`},
		{"pending login", "100.64.0.2", "NeedsLogin", `{"id":81,"state":"NeedsLogin"}`},
		{"pending approval", "100.64.0.2", "NeedsMachineAuth", `{"id":81,"state":"NeedsMachineAuth"}`},
		{"self before peer search", "100.64.0.1", "Running", `{"id":81,"state":"Running","selfMatch":true}`},
		{"direct peer", "100.64.0.2", "Running", `{"id":81,"state":"Running","peerFound":true,"peerOnline":true,"peerHostName":"direct-peer","peerPath":"direct"}`},
		{"relay peer", "100.64.0.3", "Running", `{"id":81,"state":"Running","peerFound":true,"peerOnline":true,"peerHostName":"relay-peer","peerPath":"derp","peerRelay":"test"}`},
		{"offline peer", "100.64.0.4", "Running", `{"id":81,"state":"Running","peerFound":true,"peerHostName":"offline-peer"}`},
		{"out of network map", "100.64.0.5", "Running", `{"id":81,"state":"Running"}`},
		{"unknown peer", "100.64.0.6", "Running", `{"id":81,"state":"Running"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := helper{}
			if test.backend != "" {
				status.BackendState = test.backend
				h.Local = &local.Client{OmitAuth: true, Transport: lookupStatusTransport(func(req *http.Request) (*http.Response, error) {
					if req.Method != http.MethodGet || req.URL.RequestURI() != "/localapi/v0/status" {
						t.Fatalf("unexpected daemon request: %s %s", req.Method, req.URL.RequestURI())
					}
					data, err := json.Marshal(status)
					if err != nil {
						t.Fatal(err)
					}
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data))}, nil
				})}
			}
			var out bytes.Buffer
			serve(strings.NewReader(`{"id":81,"op":"lookup","host":"`+test.address+`"}`), &out, h.Handle)
			var got, want map[string]any
			if err := json.Unmarshal(out.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(test.want), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("lookup reply %s, want %s", out.String(), test.want)
			}
		})
	}
}
