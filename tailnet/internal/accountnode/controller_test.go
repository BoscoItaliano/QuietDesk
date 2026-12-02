package accountnode

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
	"quietdesk/tailnet/internal/node"

	"tailscale.com/envknob"
	"tailscale.com/tstest/integration"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"
)

func TestMain(m *testing.M) {
	// Set cached Tailscale flags before any test starts background network workers.
	envknob.Setenv("TS_DISABLE_PORTMAPPER", "true")
	envknob.Setenv("TS_DEBUG_ALWAYS_USE_DERP", "true")
	os.Exit(m.Run())
}

func nodeRunning(t *testing.T, controller *Controller, id string) kernel.NodeStatus {
	t.Helper()
	return waitForNodeStatus(t, controller, id, func(status kernel.NodeStatus) bool {
		return status.State == "Running" && status.IP != ""
	})
}

func waitForNodeStatus(t *testing.T, controller *Controller, id string, matches func(kernel.NodeStatus) bool) kernel.NodeStatus {
	t.Helper()
	var state kernel.NodeStatus
	var err error
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
		state, err = controller.Status(id)
		if err == nil && matches(state) {
			return state
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("account node missed expected status: state=%s problem=%s error=%v", state.State, state.Problem, err)
	return kernel.NodeStatus{}
}

func TestManagedNodeEnrollmentAndBridge(t *testing.T) {
	const authKey = "synthetic managed test key"
	control := &testcontrol.Server{RequireAuthKey: authKey,
		DERPMap: integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1")}
	control.HTTPTestServer = httptest.NewServer(control)
	t.Cleanup(control.HTTPTestServer.Close)
	const line = "platform"
	makeNode := func(host string) (*Controller, kernel.LineConfig, string) {
		t.Helper()
		path := t.TempDir()
		c := New(t.Context(), path, true)
		t.Cleanup(func() {
			if err := c.StopAll(); err != nil {
				t.Error(err)
			}
		})
		config := kernel.LineConfig{ID: line, Kind: "platform", ControlURL: control.HTTPTestServer.URL, Hostname: host}
		if err := c.Ensure(config); err != nil {
			t.Fatal(err)
		}
		if status, err := c.Login(line, authKey); err != nil || status.AuthURL != "" {
			t.Fatalf("managed enrollment requested user interaction or failed: state=%s error=%v", status.State, err)
		}
		nodeRunning(t, c, line)
		return c, config, path
	}
	host, _, hostPath := makeNode("qd-host-fixture")
	viewer, _, viewerPath := makeNode("qd-viewer-fixture")
	hostIP := netip.MustParseAddr(nodeRunning(t, host, line).IP)
	// The fake coordinator does not infer online presence from its map stream.
	online := true
	for _, registered := range control.AllNodes() {
		registered.Online = &online
		control.UpdateNode(registered)
	}
	tcp, udp, port, err := node.ListenLoopback()
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	defer udp.Close()
	go echoTCP(tcp)
	go echoUDP(udp)
	if err := host.Share(port, true); err != nil {
		t.Fatal(err)
	}
	var local uint16
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		found, online, e := viewer.PeerOnline(line, hostIP)
		if e == nil && found && online {
			local, err = viewer.Open(line, hostIP, port)
			if err == nil {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if local == 0 {
		t.Fatalf("peer was unavailable through account routing: %v", err)
	}
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(local)))
	boot, origin, before, err := viewer.PublicDERPCounter(t.Context(), line)
	if err != nil || !wire.ValidDeviceUUID(boot) || origin != control.HTTPTestServer.URL {
		t.Fatalf("public DERP counter identity: %s %s %v", boot, origin, err)
	}
	roundTrip(t, "tcp", address)
	roundTrip(t, "udp", address)
	again, _, after, err := viewer.PublicDERPCounter(t.Context(), line)
	if err != nil || boot != again || after <= before {
		t.Fatalf("forced DERP round trips: before=%d after=%d err=%v", before, after, err)
	}
	if err := viewer.Close(local); err != nil {
		t.Fatal(err)
	}
	if conn, err := net.DialTimeout("tcp", address, time.Second); err == nil {
		conn.Close()
		t.Fatal("closed forward retained its loopback listener")
	}
	if err := viewer.Stop(line); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(viewerPath, "lines", line)); err != nil {
		t.Fatal("stopping removed the registered profile")
	}
	if err := host.Remove(line); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(hostPath, "lines", line)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("removing a line retained its state directory")
	}
}

func TestProfileRestartDoesNotRequireADifferentLogin(t *testing.T) {
	control := &testcontrol.Server{RequireAuth: true,
		DERPMap: integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1")}
	control.HTTPTestServer = httptest.NewServer(control)
	t.Cleanup(control.HTTPTestServer.Close)
	controller := New(t.Context(), t.TempDir(), true)
	t.Cleanup(func() { _ = controller.StopAll() })
	const line = "platform"
	config := kernel.LineConfig{ID: line, Kind: "platform", ControlURL: control.HTTPTestServer.URL, Hostname: "qd-restart-fixture"}
	if err := controller.Ensure(config); err != nil {
		t.Fatal(err)
	}
	status, err := controller.Login(line, "")
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(12 * time.Second); status.AuthURL == "" && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
		status, err = controller.Status(line)
		if err != nil {
			t.Fatal(err)
		}
	}
	if status.AuthURL == "" || !control.CompleteAuth(status.AuthURL) {
		t.Fatal("test coordinator did not approve initial login")
	}
	before := nodeRunning(t, controller, line)
	if err := controller.Stop(line); err != nil {
		t.Fatal(err)
	}
	if err := controller.Ensure(config); err != nil {
		t.Fatal(err)
	}
	if after := nodeRunning(t, controller, line); after.IP != before.IP || after.AuthURL != "" {
		t.Fatal("restarted node replaced its registered identity or required approval")
	}
}

func TestPersonalInteractiveNodeWaitsForBothApprovals(t *testing.T) {
	control := &testcontrol.Server{RequireAuth: true, RequireMachineAuth: true,
		DERPMap: integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1")}
	control.HTTPTestServer = httptest.NewServer(control)
	t.Cleanup(control.HTTPTestServer.Close)
	controller, cfg := preparePersonalNode(t, control.HTTPTestServer.URL)
	if _, err := controller.Login(cfg.ID, ""); err != nil {
		t.Fatal(err)
	}
	awaitingBrowser := waitForNodeStatus(t, controller, cfg.ID, func(status kernel.NodeStatus) bool {
		return status.State == "NeedsLogin" && status.AuthURL != ""
	})
	if awaitingBrowser.IP != "" || awaitingBrowser.Problem != "" {
		t.Fatal("node reported an address or a failure while waiting for browser approval")
	}
	if got, err := wire.ValidTailnetAuthURL(awaitingBrowser.AuthURL, cfg.ControlURL); err != nil ||
		got != awaitingBrowser.AuthURL || !control.CompleteAuth(got) {
		t.Fatal("the test coordinator did not accept its own browser approval URL")
	}
	awaitingAdmin := waitForNodeStatus(t, controller, cfg.ID, func(status kernel.NodeStatus) bool {
		return status.State == "NeedsMachineAuth"
	})
	if awaitingAdmin.Problem != "" {
		t.Fatal("node reported a failure while waiting for machine approval")
	}
	nodes := control.AllNodes()
	if len(nodes) != 1 || !control.CompleteDeviceApproval(cfg.ControlURL, cfg.ControlURL+"/admin", &nodes[0].Key) {
		t.Fatal("the test coordinator did not approve the machine")
	}
	active := nodeRunning(t, controller, cfg.ID)
	if active.AuthURL != "" || active.Problem != "" {
		t.Fatal("a running node retained a browser request or stale problem")
	}
	repeated, err := controller.Login(cfg.ID, "")
	if err != nil || repeated.State != "Running" || repeated.IP != active.IP || repeated.AuthURL != "" {
		t.Fatal("an already running node requested another browser login")
	}
}

func TestPersonalNodeReportsRecognizedRegistrationFailure(t *testing.T) {
	control := &testcontrol.Server{RequireAuthKey: "synthetic testcontrol key"}
	control.HTTPTestServer = httptest.NewServer(control)
	t.Cleanup(control.HTTPTestServer.Close)
	controller, cfg := preparePersonalNode(t, control.HTTPTestServer.URL)
	if _, err := controller.Login(cfg.ID, "synthetic rejected key"); err != nil {
		t.Fatal(err)
	}
	status := waitForNodeStatus(t, controller, cfg.ID, func(status kernel.NodeStatus) bool {
		return status.Problem == kernel.NodeProblemInvalidKey
	})
	if status.AuthURL != "" || status.IP != "" {
		t.Fatal("rejected key exposed a browser request or an address")
	}
}

func TestPersonalNodeReportsUnreachableControl(t *testing.T) {
	endpoint := httptest.NewServer(http.NotFoundHandler())
	endpoint.Close()
	controller, cfg := preparePersonalNode(t, endpoint.URL)
	if _, err := controller.Login(cfg.ID, ""); err != nil {
		t.Fatal(err)
	}
	status := waitForNodeStatus(t, controller, cfg.ID, func(status kernel.NodeStatus) bool {
		return status.Problem == kernel.NodeProblemControlUnavailable
	})
	if status.AuthURL != "" || status.IP != "" {
		t.Fatal("unreachable control exposed a browser request or an address")
	}
}

func preparePersonalNode(t *testing.T, controlURL string) (*Controller, kernel.LineConfig) {
	t.Helper()
	controller := New(t.Context(), t.TempDir(), true)
	t.Cleanup(func() {
		if err := controller.StopAll(); err != nil {
			t.Error(err)
		}
	})
	cfg := kernel.LineConfig{ID: "ln_fixture00000", Kind: "headscale", ControlURL: controlURL, Hostname: "quietdesk-fixture"}
	if err := controller.Ensure(cfg); err != nil {
		t.Fatal(err)
	}
	return controller, cfg
}

func echoTCP(listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		_, _ = io.Copy(conn, conn)
		_ = conn.Close()
	}
}

func echoUDP(listener net.PacketConn) {
	data := make([]byte, 2048)
	for {
		n, peer, err := listener.ReadFrom(data)
		if err != nil {
			return
		}
		_, _ = listener.WriteTo(data[:n], peer)
	}
}

func roundTrip(t *testing.T, network, address string) {
	t.Helper()
	conn, err := net.DialTimeout(network, address, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(7 * time.Second)); err != nil {
		t.Fatal(err)
	}
	message := "account " + network
	if _, err := io.WriteString(conn, message); err != nil {
		t.Fatal(err)
	}
	reply := make([]byte, len(message))
	if _, err := io.ReadFull(conn, reply); err != nil || string(reply) != message {
		t.Fatalf("account %s did not echo: %v", network, err)
	}
}
