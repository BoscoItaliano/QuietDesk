package kernel_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/kernel/bridge"
	"quietdesk/account/kernel/nodetest"
	"quietdesk/account/wire"
)

type pingableController struct {
	*nodetest.Controller
	mu     sync.Mutex
	probes map[string]kernel.PeerProbe
}

func (p *pingableController) PeerPing(_ context.Context, lineID string, _ netip.Addr) (kernel.PeerProbe, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if probe, ok := p.probes[lineID]; ok {
		return probe, nil
	}
	return kernel.PeerProbe{}, nil
}

type multiNodeFixture struct {
	clock   lineClock
	nodes   *pingableController
	public  ed25519.PublicKey
	private ed25519.PrivateKey

	mu                sync.Mutex
	device            wire.DeviceRegistration
	policy            wire.PublicNetworkPolicy
	hostLatencies     map[string]int
	presenceLines     []wire.PresenceLine
	lastSessionReq    wire.CreateSessionRequest
	nodeAURL          string
	nodeBURL          string
	reportedNodes     map[string]int
	enrolledNodes     map[string]int
	peerDirectoryRev  int64
	fastProbeCalls    atomic.Int32
	slowProbeCalls    atomic.Int32
	denyPublic        atomic.Bool
	failCatalog       atomic.Bool
	crossAccountNID   int
	crossAccountReply string
}

func (f *multiNodeFixture) serve(w http.ResponseWriter, r *http.Request) {
	now := f.clock.Now().Unix()
	w.Header().Set("Date", f.clock.Now().UTC().Format(http.TimeFormat))
	w.Header().Set("Content-Type", "application/json")
	var value any
	switch r.URL.Path {
	case "/api/v1/server/info":
		value = wire.ServerInfo{
			ServerID: lineIssuer, Name: "MultiNodeFixture", Registration: "closed", Time: now,
			WebURL: "http://" + r.Host, CertKeys: []wire.SigningKey{{KID: "key1", Pub: wire.EncodeB64U(f.public)}},
			Policy:   wire.ServerPolicy{CertTTL: 86400, PresenceInterval: 30},
			Features: wire.ServerFeatures{PlatformNetwork: true, PublicNodeSelection: true, IDConnect: true},
		}
	case "/api/v1/auth/login":
		var req wire.LoginRequest
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(400)
			return
		}
		f.mu.Lock()
		f.device = req.Device
		f.mu.Unlock()
		cert, err := wire.SignCertificate(wire.Certificate{
			Version: 1, KID: "key1", Issuer: lineIssuer, AccountID: lineAccount,
			DeviceUUID: req.Device.UUID, NID: 123456789, Name: req.Device.Name, Platform: req.Device.Platform,
			SignPub: req.Device.SignPub, IssuedAt: now, ExpiresAt: now + 86400,
		}, f.private)
		if err != nil {
			w.WriteHeader(500)
			return
		}
		value = wire.LoginResponse{
			Account: wire.AccountSummary{ID: lineAccount, Username: "fixture", DisplayName: "Fixture"},
			Device:  wire.DeviceSummary{UUID: req.Device.UUID, NID: 123456789, Name: req.Device.Name},
			Cert:    cert, CertExp: now + 86400, ServerTime: now,
		}
	case "/api/v1/events":
		value = wire.EventsResponse{Cursor: 0, Events: []wire.Event{}}
	case "/api/v1/devices":
		f.mu.Lock()
		own := f.device
		latA := f.hostLatencies["pf_nodea"]
		latB := f.hostLatencies["pf_nodeb"]
		rev := f.peerDirectoryRev
		f.mu.Unlock()
		on := true
		value = wire.DirectoryResponse{Rev: rev, Devices: []wire.DirectoryDevice{
			{UUID: own.UUID, NID: 123456789, Name: own.Name, Platform: own.Platform},
			{
				UUID: routePeer, NID: 987654321, Name: "Multi Host", Platform: "macos", Online: true,
				Sharing: &on, AccountDirect: &on, Port: 5908, Caps: []string{"host", "qdax1", wire.CapPublicNodes},
				Lines: []wire.DirectoryLine{
					{Line: "pf_nodea", IP: "100.64.1.51", LatencyMs: latA},
					{Line: "pf_nodeb", IP: "100.64.2.51", LatencyMs: latB},
				},
			},
		}}
	case "/api/v1/lines":
		if f.failCatalog.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		f.mu.Lock()
		policy := f.policy
		urlA, urlB := f.nodeAURL, f.nodeBURL
		f.mu.Unlock()
		if f.denyPublic.Load() {
			value = wire.LinesResponse{Rev: 3, PublicNetwork: &policy, Lines: []wire.Line{
				{ID: "platform", Kind: "platform", Name: "公共网络", Enrollment: "managed", Reason: "disabled"},
			}}
			break
		}
		value = wire.LinesResponse{
			Rev:           2,
			PublicNetwork: &policy,
			Lines: []wire.Line{
				{ID: "pf_nodea", Kind: "platform", Name: "节点 A", NodeID: "nodea", ControlURL: urlA,
					Enrollment: "managed", Hostname: "qd-123456789", Priority: 20, Available: true},
				{ID: "pf_nodeb", Kind: "platform", Name: "节点 B", NodeID: "nodeb", ControlURL: urlB,
					Enrollment: "managed", Hostname: "qd-123456789", Priority: 20, Available: true},
			},
		}
	case "/api/v1/presence":
		var req wire.PresenceRequest
		if json.NewDecoder(r.Body).Decode(&req) == nil {
			f.mu.Lock()
			f.presenceLines = slices.Clone(req.Lines)
			f.mu.Unlock()
		}
		value = wire.PresenceResponse{OK: true, Interval: 30}
	case "/api/v1/sessions":
		var req wire.CreateSessionRequest
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(400)
			return
		}
		f.mu.Lock()
		f.lastSessionReq = req
		replyLine := f.crossAccountReply
		f.mu.Unlock()
		if req.PreferredLine != "" {
			replyLine = req.PreferredLine
		}
		ip := "100.64.1.51"
		if replyLine == "pf_nodeb" {
			ip = "100.64.2.51"
		}
		value = wire.SessionOffer{
			Session:   "s_" + wire.EncodeB64U([]byte("0123456789abcdef")),
			ExpiresAt: now + 120,
			Host:      wire.SessionHost{NID: req.Target, Name: "Cross Host", Platform: "macos"},
			Routes:    []wire.SessionRoute{{Kind: wire.SessionLine, Line: replyLine, IP: ip, Port: 5908}},
		}
	default:
		if strings.HasPrefix(r.URL.Path, "/api/v1/lines/") {
			rest := strings.TrimPrefix(r.URL.Path, "/api/v1/lines/")
			lineID, action, ok := strings.Cut(rest, "/")
			if ok && wire.IsPlatformLineID(lineID) {
				switch action {
				case "enroll":
					f.mu.Lock()
					f.enrolledNodes[lineID]++
					origin := f.nodeAURL
					if lineID == "pf_nodeb" {
						origin = f.nodeBURL
					}
					f.mu.Unlock()
					value = wire.LineEnrollResponse{Mode: "authKey", AuthKey: "key-" + lineID, ExpiresAt: now + 600, ControlURL: origin}
				case "node":
					f.mu.Lock()
					f.reportedNodes[lineID]++
					f.mu.Unlock()
					value = wire.LineNodeResponse{OK: true, Verified: true}
				default:
					w.WriteHeader(404)
					return
				}
				_ = json.NewEncoder(w).Encode(value)
				return
			}
		}
		w.WriteHeader(404)
		return
	}
	_ = json.NewEncoder(w).Encode(value)
}

func multiNodeOptions(t *testing.T) (*multiNodeFixture, kernel.Options) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	allowTrue := true
	f := &multiNodeFixture{
		public:            public,
		private:           private,
		nodes:             &pingableController{Controller: nodetest.New("100.64.0.92"), probes: map[string]kernel.PeerProbe{}},
		policy:            wire.PublicNetworkPolicy{Mode: wire.PublicNetworkModeAuto, AllowClientOverride: &allowTrue},
		hostLatencies:     map[string]int{"pf_nodea": 80, "pf_nodeb": 10},
		reportedNodes:     map[string]int{},
		enrolledNodes:     map[string]int{},
		peerDirectoryRev:  2,
		crossAccountNID:   555666777,
		crossAccountReply: "pf_nodeb",
	}

	// Real local HTTP endpoints simulating two Headscale /derp/latency-check servers:
	// nodeA responds immediately (~1ms); nodeB delays 30ms.
	nodeAServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/derp/latency-check" {
			f.fastProbeCalls.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(nodeAServer.Close)
	nodeBServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/derp/latency-check" {
			f.slowProbeCalls.Add(1)
			time.Sleep(30 * time.Millisecond)
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(nodeBServer.Close)
	f.nodeAURL = nodeAServer.URL
	f.nodeBURL = nodeBServer.URL

	server := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(server.Close)

	var storage [32]byte
	if _, err := rand.Read(storage[:]); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(t.TempDir(), "state")

	return f, kernel.Options{
		StateDir:          stateDir,
		StorageKey:        storage[:],
		DefaultServer:     server.URL,
		AllowLoopbackHTTP: true,
		Foreground:        true,
		Clock:             &f.clock,
		Nodes:             f.nodes,
		LocalPrefixes:     func() []netip.Prefix { return nil },
		Device: kernel.DeviceMetadata{
			Name: "MultiViewer", Platform: "macos", AppVersion: "0.9.0",
			Caps: []string{"host", "viewer", "qdax1", wire.CapPublicNodes},
		},
	}
}

func loginMultiNode(t *testing.T, options kernel.Options) *kernel.Kernel {
	t.Helper()
	k, err := kernel.Open(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(k.Close)
	if err := k.LoginPassword(kernel.PasswordLogin{Username: "fixture", Password: "synthetic-password"}); err != nil {
		t.Fatal(err)
	}
	return k
}

func TestPublicPermissionStopsNodesAndInFlightProbes(t *testing.T) {
	f, options := multiNodeOptions(t)
	started := make(chan string, 4)
	stopped := make(chan string, 4)
	options.ProbeLatency = func(ctx context.Context, line wire.Line) (int, bool) {
		started <- line.ID
		<-ctx.Done()
		if ctx.Err() == context.Canceled {
			stopped <- line.ID
		}
		return 70, true // A late probe result must not be published.
	}
	k := loginMultiNode(t, options)
	f.nodes.SetPeer(netip.MustParseAddr("100.64.2.51"), true)
	var forward kernel.OpenedLine
	waitLineCheck(t, "forward on node b before revocation", func() bool {
		var err error
		forward, err = k.LineOpen("pf_nodeb", "100.64.2.51", 5908)
		return err == nil
	})
	waitLineCheck(t, "both public probes in flight", func() bool { return len(started) == 2 })
	waitForStop := func(id string) {
		t.Helper()
		select {
		case got := <-stopped:
			if got != id {
				t.Fatalf("stopped probe %s instead of %s", got, id)
			}
		case <-time.After(time.Second):
			t.Fatalf("probe for %s continued after shutdown", id)
		}
	}
	if err := k.SetLineEnabled("pf_nodea", false); err != nil {
		t.Fatal(err)
	}
	waitForStop("pf_nodea")
	waitLineCheck(t, "local node disabled", func() bool {
		a, _ := snapshotLine(k, "pf_nodea")
		return a.State == "disabled"
	})
	f.denyPublic.Store(true)
	f.clock.advance(16 * time.Second)
	waitForStop("pf_nodeb")
	waitLineCheck(t, "public nodes and presence withdrawn", func() bool {
		line, ok := snapshotLine(k, "platform")
		f.mu.Lock()
		defer f.mu.Unlock()
		return ok && line.State == "unavailable" && len(f.presenceLines) == 0
	})
	if _, err := k.LineOpen("pf_nodeb", "100.64.2.51", 5908); err == nil {
		t.Fatal("disabled public address still accepts forwards")
	}
	if _, err := k.LinePath(int(forward.LocalPort)); err != kernel.ErrNotFound {
		t.Fatal("disabled public node kept a live forward")
	}
	stops := map[string]int{}
	for _, call := range f.nodes.Calls() {
		switch call.Operation {
		case "stop":
			stops[call.Line]++
		case "logout", "remove", "stopAll":
			t.Fatalf("temporary permission suspension triggered %s for %s", call.Operation, call.Line)
		}
	}
	if stops["pf_nodea"] != 1 || stops["pf_nodeb"] != 1 {
		t.Fatalf("unexpected public shutdowns: %v", stops)
	}
	f.denyPublic.Store(false)
	f.clock.advance(16 * time.Second)
	waitLineCheck(t, "only locally enabled node resumed", func() bool {
		a, _ := snapshotLine(k, "pf_nodea")
		b, _ := snapshotLine(k, "pf_nodeb")
		return a.State == "disabled" && b.State == "running" && b.LatencyMs == 0
	})
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.enrolledNodes["pf_nodea"] != 1 || f.enrolledNodes["pf_nodeb"] != 1 {
		t.Fatal("restoring public permission requested a new registration")
	}
}

func TestRestartWaitsForCurrentPublicPolicy(t *testing.T) {
	f, options := multiNodeOptions(t)
	k := loginMultiNode(t, options)
	waitLineCheck(t, "cached public nodes", func() bool { return lineState(k) == "running" })
	k.Close()
	f.failCatalog.Store(true)
	before := len(f.nodes.Calls())
	reopened, err := kernel.Open(options)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	waitLineCheck(t, "first catalog refresh", func() bool { return lineState(reopened) != "" })
	if lineState(reopened) != "unavailable" {
		t.Fatal("restarted public nodes from stale settings before confirming current permissions")
	}
	f.denyPublic.Store(true)
	f.failCatalog.Store(false)
	f.clock.advance(16 * time.Second)
	waitLineCheck(t, "current permission denial", func() bool {
		line, ok := snapshotLine(reopened, "platform")
		return ok && line.State == "unavailable"
	})
	for _, call := range f.nodes.Calls()[before:] {
		if call.Operation == "ensure" || call.Operation == "login" || call.Operation == "logout" {
			t.Fatalf("stale public node contacted during %s", call.Operation)
		}
	}
}

func TestKernelMultiPublicNodesAutoOptimalFixedAndRealLatencyProbe(t *testing.T) {
	f, options := multiNodeOptions(t)
	k := loginMultiNode(t, options)

	// Wait for both public nodes to enroll, run, and complete real HTTP latency probes.
	waitLineCheck(t, "both public nodes running with measured latency", func() bool {
		snap := k.Snapshot()
		if snap.PublicNetwork == nil || snap.PublicNetwork.Mode != wire.PublicNetworkModeAuto || len(snap.Lines) != 2 {
			return false
		}
		for _, line := range snap.Lines {
			if line.State != "running" || line.LatencyMs <= 0 {
				return false
			}
		}
		return true
	})

	if f.fastProbeCalls.Load() < 2 || f.slowProbeCalls.Load() < 2 {
		t.Fatalf("expected warmed-up 2-request HTTP latency probes, got fast=%d slow=%d",
			f.fastProbeCalls.Load(), f.slowProbeCalls.Load())
	}

	// Verify presence sent real non-zero latencies for both nodes.
	waitLineCheck(t, "presence includes real latencies", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		if len(f.presenceLines) != 2 {
			return false
		}
		for _, pl := range f.presenceLines {
			if pl.LatencyMs <= 0 {
				return false
			}
		}
		return true
	})

	// Mark remote peer online on both nodes.
	f.nodes.SetPeer(netip.MustParseAddr("100.64.1.51"), true)
	f.nodes.SetPeer(netip.MustParseAddr("100.64.2.51"), true)

	// 1. Without live peer ping, dual-endpoint sum picks pf_nodeb (viewer ~30ms + host 10ms = ~40ms)
	// over pf_nodea (viewer ~1ms + host 80ms = ~81ms)!
	plan, err := k.RoutesWithTicket(t.Context(), routePeer, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Routes) != 2 || plan.Routes[0].Line != "pf_nodeb" || plan.Routes[1].Line != "pf_nodea" {
		t.Fatalf("expected dual-endpoint optimal order [pf_nodeb, pf_nodea], got %+v", plan.Routes)
	}

	// 2. With live PeerPing, direct P2P on pf_nodea beats DERP on pf_nodeb!
	f.nodes.mu.Lock()
	f.nodes.probes["pf_nodea"] = kernel.PeerProbe{Reachable: true, Direct: true, LatencyMs: 14}
	f.nodes.probes["pf_nodeb"] = kernel.PeerProbe{Reachable: true, Direct: false, LatencyMs: 10}
	f.nodes.mu.Unlock()

	planDirect, err := k.RoutesWithTicket(t.Context(), routePeer, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(planDirect.Routes) != 2 || planDirect.Routes[0].Line != "pf_nodea" {
		t.Fatalf("expected direct P2P pf_nodea first, got %+v", planDirect.Routes)
	}

	// 3. Switch to fixed mode on nodea: pf_nodeb stops, RoutesWithTicket returns ONLY pf_nodea,
	// and cross-account RoutesByNID sends PreferredLine="pf_nodea".
	pn, err := k.SetPublicNetworkMode(wire.PublicNetworkModeFixed, "nodea")
	if err != nil {
		t.Fatal(err)
	}
	if pn.Mode != wire.PublicNetworkModeFixed || pn.FixedNodeID != "nodea" || !pn.Override {
		t.Fatalf("unexpected publicNetwork snapshot: %+v", pn)
	}

	waitLineCheck(t, "pf_nodeb stopped when fixed to nodea", func() bool {
		snap := k.Snapshot()
		var aRun, bDisabled bool
		for _, l := range snap.Lines {
			if l.ID == "pf_nodea" && l.State == "running" {
				aRun = true
			}
			if l.ID == "pf_nodeb" && l.State == "disabled" && strings.Contains(l.Message, "固定") {
				bDisabled = true
			}
		}
		return aRun && bDisabled
	})

	planFixed, err := k.RoutesWithTicket(t.Context(), routePeer, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(planFixed.Routes) != 1 || planFixed.Routes[0].Line != "pf_nodea" {
		t.Fatalf("fixed mode must restrict routes to pf_nodea only, got %+v", planFixed.Routes)
	}

	idPlan, err := k.RoutesByNID(t.Context(), f.crossAccountNID, false)
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	sentPreferred := f.lastSessionReq.PreferredLine
	f.mu.Unlock()
	if sentPreferred != "pf_nodea" || len(idPlan.Routes) != 1 || idPlan.Routes[0].Line != "pf_nodea" {
		t.Fatalf("cross-account fixed mode did not pass preferredLine pf_nodea: req=%q plan=%+v", sentPreferred, idPlan.Routes)
	}

	// 4. Reset to server default ("") brings pf_nodeb back online.
	pnReset, err := k.SetPublicNetworkMode("", "")
	if err != nil {
		t.Fatal(err)
	}
	if pnReset.Mode != wire.PublicNetworkModeAuto || pnReset.Override {
		t.Fatalf("expected reset to server auto mode, got %+v", pnReset)
	}
	waitLineCheck(t, "pf_nodeb resumes after reset to auto", func() bool {
		for _, l := range k.Snapshot().Lines {
			if l.ID == "pf_nodeb" && l.State == "running" {
				return true
			}
		}
		return false
	})

	// 5. Server locks allowClientOverride=false => SetPublicNetworkMode rejects with not_allowed.
	allowFalse := false
	f.mu.Lock()
	f.policy = wire.PublicNetworkPolicy{Mode: wire.PublicNetworkModeFixed, FixedNodeID: "nodeb", AllowClientOverride: &allowFalse}
	f.mu.Unlock()
	f.clock.advance(20 * time.Second)

	waitLineCheck(t, "locked server policy applied", func() bool {
		pn := k.Snapshot().PublicNetwork
		return pn != nil && !pn.AllowClientOverride && pn.Mode == wire.PublicNetworkModeFixed && pn.FixedNodeID == "nodeb"
	})
	if _, err := k.SetPublicNetworkMode(wire.PublicNetworkModeAuto, ""); err == nil {
		t.Fatal("expected locked policy to reject client override")
	} else if kernel.PublicError(err).Code != "not_allowed" {
		t.Fatalf("expected not_allowed error, got %+v", kernel.PublicError(err))
	}

	// 6. Bridge RPC "account.publicNetwork.set" wires cleanly through Bridge.Dispatch.
	k.Close()
	allowTrue2 := true
	f.mu.Lock()
	f.policy = wire.PublicNetworkPolicy{Mode: wire.PublicNetworkModeAuto, AllowClientOverride: &allowTrue2}
	f.mu.Unlock()
	b := bridge.New(kernel.Options{
		StateDir:          options.StateDir,
		AllowLoopbackHTTP: true,
		Clock:             &f.clock,
		Nodes:             f.nodes,
		LocalPrefixes:     func() []netip.Prefix { return nil },
	})
	defer b.Close()
	fg := true
	if _, err := b.Start(bridge.StartParams{
		StorageKey:    encodeBase64Key(options.StorageKey),
		DefaultServer: options.DefaultServer,
		Foreground:    &fg,
		Device: kernel.DeviceMetadata{
			Name: "MultiViewer", Platform: "macos", AppVersion: "0.9.0",
			Caps: []string{"host", "viewer", "qdax1", wire.CapPublicNodes},
		},
	}); err != nil {
		t.Fatal(err)
	}
	waitLineCheck(t, "bridge refreshed unlocked policy", func() bool {
		resp := b.Dispatch(t.Context(), bridge.Request{ID: 1, Op: "account.state", Params: json.RawMessage(`{}`)})
		snap, ok := resp.Result.(kernel.Snapshot)
		return ok && snap.PublicNetwork != nil && snap.PublicNetwork.AllowClientOverride
	})
	rpcResp := b.Dispatch(t.Context(), bridge.Request{
		ID:     2,
		Op:     "account.publicNetwork.set",
		Params: json.RawMessage(`{"mode":"fixed","fixedNodeID":"nodeb"}`),
	})
	if rpcResp.Error != nil {
		t.Fatalf("bridge RPC account.publicNetwork.set failed: %+v", rpcResp.Error)
	}
	gotPN, ok := rpcResp.Result.(kernel.PublicNetworkSnapshot)
	if !ok || gotPN.Mode != wire.PublicNetworkModeFixed || gotPN.FixedNodeID != "nodeb" || !gotPN.Override {
		t.Fatalf("unexpected RPC result: %#v", rpcResp.Result)
	}
}

func encodeBase64Key(key []byte) string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	out := make([]byte, 44)
	di, si := 0, 0
	for si+3 <= len(key) {
		v := uint(key[si])<<16 | uint(key[si+1])<<8 | uint(key[si+2])
		out[di] = alphabet[(v>>18)&0x3f]
		out[di+1] = alphabet[(v>>12)&0x3f]
		out[di+2] = alphabet[(v>>6)&0x3f]
		out[di+3] = alphabet[v&0x3f]
		si += 3
		di += 4
	}
	v := uint(key[si])<<16 | uint(key[si+1])<<8
	out[di] = alphabet[(v>>18)&0x3f]
	out[di+1] = alphabet[(v>>12)&0x3f]
	out[di+2] = alphabet[(v>>6)&0x3f]
	out[di+3] = '='
	return string(out)
}
