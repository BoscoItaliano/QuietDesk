package e2e

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
	protocol "quietdesk/relay"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/presence"
	"quietdesk/server/internal/relay"
)

func TestKernelsCompleteIDSessionWithLiveServiceAndRelay(t *testing.T) {
	f := runServer(t)
	if err := config.Update(t.Context(), f.db, func(s *config.Settings) error {
		s.IDConnect, s.PlatformRelay = true, true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	address, trust := accountIDRelay(t, f)
	for _, name := range []string{"id-viewer", "id-host"} {
		if _, err := f.service.Accounts.CreateAdmin(t.Context(), accounts.NewAccount{Username: name, Password: password}); err != nil {
			t.Fatal(err)
		}
	}
	login := func(name, username string) installation {
		t.Helper()
		device := openKernel(t, f.url, name)
		if err := device.LoginPassword(kernel.PasswordLogin{Username: username, Password: password}); err != nil {
			t.Fatal(err)
		}
		waitSnapshot(t, device.Kernel, func(s kernel.Snapshot) bool {
			return s.Phase == kernel.LoggedIn && s.Server.Features.IDConnect && s.Server.Features.PlatformRelay && len(s.Devices) > 0
		})
		return device
	}
	host := login("Synthetic code host", "id-host")
	viewer := login("Synthetic code viewer", "id-viewer")
	same := login("Synthetic same-account host", "id-viewer")
	if err := same.SetHost(kernel.HostStatus{Sharing: true, Port: 5909, LAN: []string{"192.168.50.91"}}); err != nil {
		t.Fatal(err)
	}
	if err := viewer.SetHost(kernel.HostStatus{LAN: []string{"192.168.50.90"}, LANPrefixes: []netip.Prefix{netip.MustParsePrefix("192.168.50.90/24")}}); err != nil {
		t.Fatal(err)
	}
	sameDevice := same.Snapshot().Device
	waitSnapshot(t, viewer.Kernel, func(s kernel.Snapshot) bool { return peerPresent(s.Devices, sameDevice.UUID, "", "connectable") })
	legacy, err := viewer.Routes(sameDevice.UUID)
	if err != nil {
		t.Fatal(err)
	}
	byID, err := viewer.RoutesByNID(t.Context(), sameDevice.NID, false)
	if err != nil || !reflect.DeepEqual(legacy, byID) {
		t.Fatal("same-account numeric ID changed the ordinary route plan")
	}

	if err := host.SetHost(kernel.HostStatus{Sharing: true, Port: 5908}); err != nil {
		t.Fatal(err)
	}
	before, err := host.SetIDConnect(kernel.IDConnectPatch{})
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := host.HostTicket(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	again, err := host.HostTicket(t.Context())
	if err != nil || again.Ticket != ticket.Ticket || !slices.Equal(again.OwnerKey, ticket.OwnerKey) {
		t.Fatal("host did not reuse its cached role ticket and owner key")
	}
	publishRelayHost(t, f, host, ticket, address, trust)
	device := host.Snapshot().Device

	plan, err := viewer.RoutesByNID(t.Context(), device.NID, true)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Mode != "code" || len(plan.Routes) != 1 || plan.Routes[0].Kind != "relay" ||
		plan.Routes[0].RelayRoute == nil || plan.Routes[0].DeviceID != device.UUID || !plan.Routes[0].Mux1 || plan.Routes[0].RelayAttempt == "" {
		t.Fatal("server did not produce a scoped relay offer")
	}
	requireRelayUDP(t, plan, ticket.Node)
	renewed, err := viewer.ViewerTicket(t.Context(), "", plan.Session)
	if err != nil || renewed.DeviceID != device.UUID || renewed.Node != ticket.Node {
		t.Fatal("session relay ticket did not preserve target binding")
	}
	result, end := exchangeIDOverPipe(t, viewer.Kernel, host.Kernel, plan, before.Code)
	if !result.OK || result.Credential == nil || result.Credential.Scope != wire.ScopeDesktop || end != "" {
		t.Fatal("real signed cross-account offer failed to produce desktop credentials")
	}
	for _, side := range []struct {
		installation
		role string
	}{{viewer, "viewer"}, {host, "host"}} {
		if err := side.BeginIDSession(t.Context(), plan.Session, side.role, "relay"); err != nil {
			t.Fatal(err)
		}
	}
	var first int64
	if err := f.db.QueryRow(`SELECT last_heartbeat_at FROM sessions WHERE id=?`, plan.Session).Scan(&first); err != nil {
		t.Fatal(err)
	}
	waitIDCondition(t, "authenticated periodic heartbeat", func() bool {
		var current int64
		err := f.db.QueryRow(`SELECT last_heartbeat_at FROM sessions WHERE id=? AND state='active'`, plan.Session).Scan(&current)
		return err == nil && current > first
	})
	if err := host.EndIDSession(t.Context(), plan.Session, wire.SessionOK, 1); err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, viewer.Kernel, func(s kernel.Snapshot) bool { return slices.Contains(s.EndedSessions, plan.Session) })
	after := host.Snapshot().IDConnect
	if after == nil || before.Code == after.Code {
		t.Fatal("the host did not rotate its code after the active session ended")
	}
	if _, err := viewer.ViewerTicket(t.Context(), "", plan.Session); err == nil {
		t.Fatal("ended session still obtained a relay ticket")
	}

	plan, err = viewer.RoutesByNID(t.Context(), device.NID, true)
	if err != nil {
		t.Fatal(err)
	}
	result, end = exchangeIDOverPipe(t, viewer.Kernel, host.Kernel, plan, "test-only wrong code")
	if result.OK || result.Reason != wire.ExchangeBadSecret || end != plan.Session {
		t.Fatal("the authenticated rejection did not reach the viewer")
	}
	var failures int
	if err := f.db.QueryRow(`SELECT count(*) FROM sessions WHERE id=? AND bad_secret_at IS NOT NULL`, plan.Session).Scan(&failures); err != nil || failures != 0 {
		t.Fatal("the server ended the session before the rejection frame was delivered")
	}
	if err := host.CompleteIDRejection(end); err != nil {
		t.Fatal(err)
	}
	waitIDCondition(t, "signed host bad-secret tally", func() bool {
		var actual int
		err := f.db.QueryRow(`SELECT count(*) FROM sessions WHERE id=? AND bad_secret_at IS NOT NULL AND result='bad_secret'`, plan.Session).Scan(&actual)
		return err == nil && actual == 1
	})
	if strings.Contains(f.logs.String(), before.Code) || strings.Contains(f.logs.String(), ticket.Ticket) {
		t.Fatal("session log included local code or ticket")
	}
}

func publishRelayHost(t *testing.T, f fixture, host installation, ticket kernel.HostRelayTicket, address string, trust *tls.Config) {
	t.Helper()
	conn, err := tls.Dial("tcp", address, trust)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if err := protocol.WriteMessage(conn, protocol.Message{Op: "register", DeviceID: ticket.DeviceID,
		Ticket: &ticket.Ticket, OwnerKey: ticket.OwnerKey}); err != nil {
		t.Fatal(err)
	}
	registered, err := protocol.ReadMessage(conn)
	if err != nil || registered.Op != "registered" {
		t.Fatal("real relay rejected the kernel's host ticket")
	}
	_ = conn.SetDeadline(time.Time{})
	if err := host.RelayHostStatus(ticket.Node, true); err != nil {
		t.Fatal(err)
	}
	device := host.Snapshot().Device
	hostAccount := host.Snapshot().Account.ID
	var epoch int64
	if err := f.db.QueryRow(`SELECT presence_epoch FROM devices WHERE uuid=?`, device.UUID).Scan(&epoch); err != nil {
		t.Fatal(err)
	}
	waitIDCondition(t, "real host presence", func() bool {
		var ready bool
		_ = f.service.Presence.WithOnline(func(lookup presence.Lookup) error {
			status, ok := lookup(hostAccount, device.UUID, epoch)
			ready = ok && status.Sharing && status.IDConnect && status.Relay != nil && status.Relay.Online
			return nil
		})
		return ready
	})

}

func TestPhaseTwoAutoSuspensionFromKernelProofs(t *testing.T) {
	f, fingerprint := pinnedAccountFixture(t)
	if err := config.Update(t.Context(), f.db, func(s *config.Settings) error {
		s.IDConnect, s.PlatformRelay = true, true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	address, trust := accountIDRelay(t, f)
	for _, username := range []string{"synthetic-suspension-viewer", "synthetic-suspension-targets"} {
		if _, err := f.service.Accounts.CreateAdmin(t.Context(), accounts.NewAccount{Username: username, Password: password}); err != nil {
			t.Fatal(err)
		}
	}
	signIn := func(name, username string) installation {
		t.Helper()
		device := openKernel(t, "", name)
		if _, err := device.SetServer(t.Context(), f.url, fingerprint); err != nil {
			t.Fatal(err)
		}
		if err := device.LoginPassword(kernel.PasswordLogin{Username: username, Password: password}); err != nil {
			t.Fatal(err)
		}
		waitSnapshot(t, device.Kernel, func(s kernel.Snapshot) bool {
			return s.Phase == kernel.LoggedIn && s.Server.Features.IDConnect && s.Server.Features.PlatformRelay
		})
		return device
	}
	const viewerName = "synthetic-suspension-viewer"
	const hostName = "synthetic-suspension-targets"
	viewer := signIn("Synthetic requesting device", viewerName)
	sibling := signIn("Synthetic sibling device", viewerName)
	targets := []installation{
		signIn("Synthetic suspension target A", hostName),
		signIn("Synthetic suspension target B", hostName),
	}
	for index, host := range targets {
		if err := host.SetHost(kernel.HostStatus{Sharing: true, Port: 5908 + index}); err != nil {
			t.Fatal(err)
		}
		before, err := host.SetIDConnect(kernel.IDConnectPatch{})
		if err != nil || before.Code == "" {
			t.Fatal("host did not initialize a temporary code")
		}
		ticket, err := host.HostTicket(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		publishRelayHost(t, f, host, ticket, address, trust)
		for attempt := range 5 {
			plan, err := viewer.RoutesByNID(t.Context(), host.Snapshot().Device.NID, true)
			if err != nil {
				t.Fatalf("target %d proof %d: %v", index+1, attempt+1, err)
			}
			result, end := exchangeIDOverPipe(t, viewer.Kernel, host.Kernel, plan, "synthetic incorrect verification")
			if result.OK || result.Reason != wire.ExchangeBadSecret || end != plan.Session {
				t.Fatal("genuine host did not authenticate and reject a wrong proof")
			}
			if err := host.CompleteIDRejection(end); err != nil {
				t.Fatal(err)
			}
			waitSnapshot(t, viewer.Kernel, func(snapshot kernel.Snapshot) bool {
				return slices.Contains(snapshot.EndedSessions, plan.Session)
			})
		}
		after := host.Snapshot().IDConnect
		if after == nil || after.Code == before.Code || after.LockedUntil <= time.Now().Unix() {
			t.Fatal("five actual bad proofs did not rotate and lock the host")
		}
	}
	nid := targets[0].Snapshot().Device.NID
	if _, err := sibling.RoutesByNID(t.Context(), nid, true); kernel.PublicError(err).Code != string(wire.CodeQuotaExceeded) {
		t.Fatalf("a second device belonging to the suspended account did not receive quota_exceeded: %v", err)
	}
	if _, err := viewer.RoutesByNID(t.Context(), nid, true); kernel.PublicError(err).Code != string(wire.CodeQuotaExceeded) {
		t.Fatalf("the original device could still start an ID session: %v", err)
	}
	var attempts, audited int
	if err := f.db.QueryRow("SELECT count(*) FROM sessions WHERE result='bad_secret' AND bad_secret_at IS NOT NULL").Scan(&attempts); err != nil || attempts != 10 {
		t.Fatal("service did not count exactly ten signed host failures")
	}
	if err := f.db.QueryRow("SELECT count(*) FROM audit WHERE action='session.viewer_suspended'").Scan(&audited); err != nil || audited != 1 {
		t.Fatal("automatic account-wide suspension was not audited once")
	}
	if sibling.Snapshot().Phase != kernel.LoggedIn {
		t.Fatal("ID suspension incorrectly removed the device's account access")
	}
	t.Log("PASS ten authenticated failures on two targets rotate and lock each code, audit one account-wide ID suspension, and leave the account logged in")
}

func accountIDRelay(t *testing.T, f fixture) (string, *tls.Config) {
	t.Helper()
	return namedAccountRelay(t, f, "rfixtureid")
}

func namedAccountRelay(t *testing.T, f fixture, node string) (string, *tls.Config) {
	t.Helper()
	_, signing, err := f.ring.PublicKeys(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	keys := make(map[string]ed25519.PublicKey, len(signing))
	for _, key := range signing {
		value, err := key.PublicKey()
		if err != nil {
			t.Fatal(err)
		}
		keys[key.KID] = value
	}
	address, pin, trust := startRelayFixture(t, protocol.Config{TicketKeys: keys, TicketIssuer: f.issuer, NodeID: node})
	if _, err := f.service.Relay.Upsert(t.Context(), relay.Node{ID: node, Name: "Synthetic ID relay", Address: "tls://" + address,
		CertSHA256: &pin, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if health, err := f.service.Relay.Check(t.Context(), node); err != nil || !health.Ticket {
		t.Fatal("relay fixture failed signed health check")
	}
	return address, trust
}

func requireRelayUDP(t *testing.T, plan kernel.RoutePlan, node string) {
	t.Helper()
	// The fixture publishes UDP=false until media negotiation, just like an idle desktop.
	if len(plan.Routes) != 1 || plan.Routes[0].Kind != "relay" || plan.Routes[0].RelayRoute == nil ||
		plan.Routes[0].Node != node || plan.Routes[0].UDP == nil || !*plan.Routes[0].UDP {
		t.Fatal("a UDP-capable relay must allow a probe before the host binds its media socket")
	}
}

func TestSameAccountRelaySwitchKeepsOriginalRegistration(t *testing.T) {
	f := runServer(t)
	if err := config.Update(t.Context(), f.db, func(s *config.Settings) error {
		s.PlatformRelay, s.ClientRouteSwitch = true, true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	type endpoint struct {
		address string
		trust   *tls.Config
	}
	nodes := map[string]endpoint{}
	for _, id := range []string{"ra", "rb"} {
		address, trust := namedAccountRelay(t, f, id)
		nodes[id] = endpoint{address, trust}
	}
	const name = "switch-peer"
	if _, err := f.service.Accounts.CreateAdmin(t.Context(), accounts.NewAccount{Username: name, Password: password}); err != nil {
		t.Fatal(err)
	}
	login := func(label string) installation {
		client := openKernel(t, f.url, label)
		if err := client.LoginPassword(kernel.PasswordLogin{Username: name, Password: password}); err != nil {
			t.Fatal(err)
		}
		waitSnapshot(t, client.Kernel, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn && s.Server.Features.ClientRouteSwitch })
		return client
	}
	host, viewer := login("Switch host"), login("Switch viewer")
	if err := host.SetHost(kernel.HostStatus{Sharing: true, Port: 5908}); err != nil {
		t.Fatal(err)
	}
	primary, err := host.HostTicket(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	target := host.Snapshot().Device.UUID
	dial := func(id string) net.Conn {
		c, err := tls.Dial("tcp", nodes[id].address, nodes[id].trust)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		c.SetDeadline(time.Now().Add(12 * time.Second))
		return c
	}
	register := func(ticket kernel.HostRelayTicket) (net.Conn, protocol.Message) {
		c := dial(ticket.Node)
		if err := protocol.WriteMessage(c, protocol.Message{Op: "register", DeviceID: target, Ticket: &ticket.Ticket, OwnerKey: ticket.OwnerKey}); err != nil {
			t.Fatal(err)
		}
		registered, err := protocol.ReadMessage(c)
		if err != nil || registered.Op != "registered" {
			t.Fatal("relay host registration failed")
		}
		return c, registered
	}
	first, registered := register(primary)
	if err := host.RelayHostRegistrationStatus(primary.Node, true, true); err != nil {
		t.Fatal(err)
	}
	waitIDCondition(t, "both authorized relay choices", func() bool {
		list, err := viewer.RelayNodes(t.Context(), target)
		return err == nil && len(list.Nodes) == 2
	})
	regular, err := viewer.RouteBatch(t.Context(), target, true, "relay")
	if err != nil {
		t.Fatal(err)
	}
	requireRelayUDP(t, regular, primary.Node)
	numeric, err := viewer.RoutesByNID(t.Context(), host.Snapshot().Device.NID, true)
	if err != nil || numeric.Mode != "account" {
		t.Fatalf("same-account numeric ID did not resolve to an account route: %v", err)
	}
	requireRelayUDP(t, numeric, primary.Node)
	other := "ra"
	if primary.Node == other {
		other = "rb"
	}
	type result struct {
		plan kernel.RoutePlan
		err  error
	}
	done := make(chan result, 1)
	go func() {
		plan, err := viewer.SwitchRelay(t.Context(), target, other)
		done <- result{plan, err}
	}()
	waitSnapshot(t, host.Kernel, func(s kernel.Snapshot) bool { return slices.Contains(s.RelayRequests, other) })
	extra, err := host.ExtraHostTicket(t.Context(), other)
	if err != nil || extra.Node != other || !bytes.Equal(extra.OwnerKey, primary.OwnerKey) {
		t.Fatalf("alternate registration: %v", err)
	}
	second, registeredSecond := register(extra)
	if err := host.ExtraHostStatus(other, true); err != nil {
		t.Fatal(err)
	}
	switched := <-done
	if switched.err != nil || len(switched.plan.Routes) != 1 || switched.plan.Routes[0].SelectedNode != other {
		t.Fatalf("missing selected relay: %v", switched.err)
	}
	requireRelayUDP(t, switched.plan, other)
	start := switched.plan.Routes[0]
	connect := func(h kernel.HostRelayTicket, registration net.Conn, ready protocol.Message, ticket wire.RelayTicketResponse) {
		client, accepted := dial(h.Node), dial(h.Node)
		if err := protocol.WriteMessage(client, protocol.Message{Op: "connect", DeviceID: target, Ticket: &ticket.Ticket}); err != nil {
			t.Fatal(err)
		}
		incoming, err := protocol.ReadMessage(registration)
		if err != nil || incoming.Op != "incoming" {
			t.Fatal("missing incoming circuit")
		}
		if err := protocol.WriteMessage(accepted, protocol.Message{Op: "accept", DeviceID: target, Ticket: &h.Ticket, Registration: ready.Registration, CircuitID: incoming.CircuitID}); err != nil {
			t.Fatal(err)
		}
		for _, c := range []net.Conn{client, accepted} {
			if reply, err := protocol.ReadMessage(c); err != nil || reply.Op != "ready" {
				t.Fatal("circuit failed")
			}
		}
		if _, err := client.Write([]byte{42}); err != nil {
			t.Fatal(err)
		}
		var b [1]byte
		if _, err := io.ReadFull(accepted, b[:]); err != nil || b[0] != 42 {
			t.Fatal("wrong circuit")
		}
	}
	selected, err := viewer.ViewerSelectedTicket(t.Context(), target, "", start.RelayAttempt, "connect", other)
	if err != nil || selected.Node != other {
		t.Fatal("selected ticket is not scoped to the alternate node")
	}
	connect(extra, second, registeredSecond, selected)
	ordinary, err := viewer.ViewerTicket(t.Context(), target, "")
	if err != nil || ordinary.Node != primary.Node {
		t.Fatal("switch displaced primary node")
	}
	connect(primary, first, registered, ordinary)
	if err := config.Update(t.Context(), f.db, func(s *config.Settings) error { s.ClientRouteSwitch = false; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := viewer.ViewerSelectedTicket(t.Context(), target, "", "", "", other); err == nil {
		t.Fatal("renewed a switch ticket after policy withdrawal")
	}
}

func startRelayFixture(t *testing.T, cfg protocol.Config) (string, string, *tls.Config) {
	t.Helper()
	address, pin, trust, _, _, _ := startRestartableRelayFixture(t, cfg)
	return address, pin, trust
}

func startRestartableRelayFixture(t *testing.T, cfg protocol.Config) (string, string, *tls.Config, func(), func(), func()) {
	t.Helper()
	source := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	certificate := source.TLS.Certificates[0]
	source.Close()
	address := "127.0.0.1:0"
	var stop func()
	stopRelay := func() {
		if stop != nil {
			stop()
			stop = nil
		}
	}
	startRelay := func() {
		t.Helper()
		if stop != nil {
			t.Fatal("fixture relay already started")
		}
		var err error
		var listener net.Listener
		var packets net.PacketConn
		for range 6 {
			listener, err = tls.Listen("tcp4", address, &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12})
			if err != nil {
				t.Fatal(err)
			}
			packets, err = net.ListenPacket("udp4", listener.Addr().String())
			if err == nil {
				break
			}
			_ = listener.Close()
		}
		if err != nil {
			t.Fatal("could not bind a paired TCP/UDP relay port")
		}
		service, err := protocol.NewServer(cfg)
		if err != nil {
			_ = listener.Close()
			_ = packets.Close()
			t.Fatal(err)
		}
		address = listener.Addr().String()
		done := make(chan struct{})
		go func() { defer close(done); _ = service.Serve(listener, packets) }()
		stop = func() { _ = service.Close(); _ = listener.Close(); _ = packets.Close(); <-done }
	}
	startCapacityReply := func() {
		t.Helper()
		stopRelay()
		listener, err := tls.Listen("tcp4", address, &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12})
		if err != nil {
			t.Fatal("could not bind the synthetic capacity endpoint")
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
				req, err := protocol.ReadMessage(conn)
				if err == nil && req.Op == "connect" && bytes.Equal(req.AccessKey, cfg.AccessKey) {
					_ = protocol.WriteMessage(conn, protocol.Message{Op: "error", Error: "capacity"})
				}
				_ = conn.Close()
			}
		}()
		stop = func() { _ = listener.Close(); <-done }
	}
	startRelay()
	t.Cleanup(stopRelay)
	fingerprint := sha256.Sum256(certificate.Certificate[0])
	pin := hex.EncodeToString(fingerprint[:])
	leaf, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return address, pin, &tls.Config{RootCAs: pool, ServerName: "127.0.0.1", MinVersion: tls.VersionTLS12}, stopRelay, startRelay, startCapacityReply
}

func waitIDCondition(t *testing.T, name string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", name)
}

func exchangeIDOverPipe(t *testing.T, viewer, host *kernel.Kernel, plan kernel.RoutePlan, value string) (kernel.ExchangeResult, string) {
	t.Helper()
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	_ = client.SetDeadline(time.Now().Add(6 * time.Second))
	_ = server.SetDeadline(time.Now().Add(6 * time.Second))
	type delivered struct {
		end string
		err error
	}
	done := make(chan delivered, 1)
	go func() {
		end, err := func() (string, error) {
			start, err := host.HostStart()
			if err != nil {
				return "", err
			}
			v1, err := readIDFrame(server)
			if err != nil {
				return "", err
			}
			h1, err := host.HostStep(t.Context(), start.Session, v1)
			if err != nil {
				return "", err
			}
			if err := writeIDFrame(server, h1.Send); err != nil {
				return "", err
			}
			v2, err := readIDFrame(server)
			if err != nil {
				return "", err
			}
			h2, err := host.HostStep(t.Context(), start.Session, v2)
			if err != nil {
				return "", err
			}
			if h2.Decision != nil {
				if h2.Decision.Session != plan.Session || h2.Decision.Scope != wire.ScopeDesktop {
					return "", errors.New("host decision was not bound to the offered desktop session")
				}
				key := make([]byte, 32)
				if _, err := rand.Read(key); err != nil {
					return "", err
				}
				defer clear(key)
				h2, err = host.HostFinish(start.Session, true, &kernel.ExchangeCredential{
					ID: "e4b1aff3-d3ba-4627-91f6-db63e62d04e6", Key: key, Scope: wire.ScopeDesktop, ExpiresAt: h2.Decision.ExpiresAt,
				})
				if err != nil {
					return "", err
				}
			}
			return h2.EndSession, writeIDFrame(server, h2.Send)
		}()
		done <- delivered{end: end, err: err}
	}()
	start, err := viewer.ViewerStartID(plan.Target.NID, value, plan.Session)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeIDFrame(client, start.Send); err != nil {
		t.Fatal(err)
	}
	h1, err := readIDFrame(client)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := viewer.ViewerStep(t.Context(), start.Session, h1)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeIDFrame(client, v2.Send); err != nil {
		t.Fatal(err)
	}
	h2, err := readIDFrame(client)
	if err != nil {
		t.Fatal(err)
	}
	final, err := viewer.ViewerStep(t.Context(), start.Session, h2)
	if err != nil || final.Result == nil {
		t.Fatal("viewer did not authenticate the final frame")
	}
	result := <-done
	if result.err != nil {
		t.Fatal(result.err)
	}
	return *final.Result, result.end
}

func readIDFrame(conn net.Conn) ([]byte, error) {
	var length uint16
	if err := binary.Read(conn, binary.BigEndian, &length); err != nil {
		return nil, err
	}
	if length == 0 || length > 8192 {
		return nil, errors.New("invalid test frame length")
	}
	data := make([]byte, length)
	_, err := io.ReadFull(conn, data)
	return data, err
}

func writeIDFrame(conn net.Conn, data []byte) error {
	if len(data) == 0 || len(data) > 8192 {
		return errors.New("invalid test frame length")
	}
	if err := binary.Write(conn, binary.BigEndian, uint16(len(data))); err != nil {
		return err
	}
	_, err := conn.Write(data)
	return err
}

func TestRetiredRelayMigration(t *testing.T) {
	testRelayMigration(t, false)
}
func TestLocalPlatformRelayMigration(t *testing.T) { testRelayMigration(t, true) }
func testRelayMigration(t *testing.T, local bool) {
	f := runServer(t)
	if err := config.Update(t.Context(), f.db, func(s *config.Settings) error {
		s.PlatformRelayList = local
		s.PlatformRelay, s.ClientRouteSwitch = true, true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	type endpoint struct {
		address string
		trust   *tls.Config
	}
	nodes := map[string]endpoint{}
	for _, id := range []string{"ra", "rb"} {
		address, trust := namedAccountRelay(t, f, id)
		nodes[id] = endpoint{address, trust}
	}
	const name = "switch-peer"
	if _, err := f.service.Accounts.CreateAdmin(t.Context(), accounts.NewAccount{Username: name, Password: password}); err != nil {
		t.Fatal(err)
	}
	login := func(label string) installation {
		var client installation
		if local {
			ip := "100.64.0.12"
			if label == "Switch viewer" {
				ip = "100.64.0.13"
			}
			client = openRelayListKernel(t, f.url, label, ip)
		} else {
			client = openKernel(t, f.url, label)
		}
		if err := client.LoginPassword(kernel.PasswordLogin{Username: name, Password: password}); err != nil {
			t.Fatal(err)
		}
		waitSnapshot(t, client.Kernel, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn && s.Server.Features.ClientRouteSwitch })
		if local {
			waitSnapshot(t, client.Kernel, func(s kernel.Snapshot) bool { return len(s.PlatformRelays) == 2 })
		}
		return client
	}
	host, viewer := login("Switch host"), login("Switch viewer")
	if err := host.SetHost(kernel.HostStatus{Sharing: true, Port: 5908}); err != nil {
		t.Fatal(err)
	}
	primary, err := host.HostTicket(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	target := host.Snapshot().Device.UUID
	dial := func(id string) net.Conn {
		c, err := tls.Dial("tcp", nodes[id].address, nodes[id].trust)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		c.SetDeadline(time.Now().Add(12 * time.Second))
		return c
	}
	register := func(ticket kernel.HostRelayTicket) (net.Conn, protocol.Message) {
		c := dial(ticket.Node)
		if err := protocol.WriteMessage(c, protocol.Message{Op: "register", DeviceID: target, Ticket: &ticket.Ticket, OwnerKey: ticket.OwnerKey}); err != nil {
			t.Fatal(err)
		}
		registered, err := protocol.ReadMessage(c)
		if err != nil || registered.Op != "registered" {
			t.Fatal("relay host registration failed")
		}
		return c, registered
	}
	register(primary)
	if err := host.RelayHostRegistrationStatus(primary.Node, true, true); err != nil {
		t.Fatal(err)
	}
	waitIDCondition(t, "both authorized relay choices", func() bool {
		list, err := viewer.RelayNodes(t.Context(), target)
		return err == nil && len(list.Nodes) == 2
	})
	regular, err := viewer.RouteBatch(t.Context(), target, true, "relay")
	if err != nil {
		t.Fatal(err)
	}
	requireRelayUDP(t, regular, primary.Node)

	epoch := host.Snapshot().RelayEpoch
	if local {
		if err := host.SetPlatformRelayEnabled(primary.Node, false); err != nil {
			t.Fatal(err)
		}
	} else if err := f.service.Relay.SetEnabled(t.Context(), primary.Node, false); err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, host.Kernel, func(s kernel.Snapshot) bool { return s.RelayEpoch > epoch })
	next, err := host.HostTicket(t.Context())
	if err != nil || next.Node == primary.Node {
		t.Fatalf("migration: %v", err)
	}
	register(next)
	if err := host.RelayHostStatus(next.Node, true); err != nil {
		t.Fatal(err)
	}
	waitIDCondition(t, "migrated plan", func() bool {
		p, err := viewer.RouteBatch(t.Context(), target, true, "relay")
		return err == nil && len(p.Routes) == 1 && p.Routes[0].Node == next.Node
	})

	if local {
		if err := viewer.SetPlatformRelayEnabled(next.Node, false); err != nil {
			t.Fatal(err)
		}
		plan, err := viewer.RouteBatch(t.Context(), target, true, "relay")
		if len(plan.Routes) != 0 || kernel.PublicError(err).Message != "对方登记的平台中继节点「Synthetic ID relay」已在本机停用" {
			t.Fatalf("blocked route: %v", kernel.PublicError(err).Message)
		}
		if err := viewer.SetPlatformRelayEnabled(next.Node, true); err != nil {
			t.Fatal(err)
		}
		plan, err = viewer.RouteBatch(t.Context(), target, true, "relay")
		if err != nil {
			t.Fatal(err)
		}
		requireRelayUDP(t, plan, next.Node)
	}
}
