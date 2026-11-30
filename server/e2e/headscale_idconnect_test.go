//go:build headscale

package e2e

import (
	"fmt"
	"io"
	"net"
	"slices"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/config"
)

func verifyHeadscaleKernelIDSession(t *testing.T, f fixture, fingerprint, helper string) {
	t.Helper()
	if helper == "" {
		t.Fatal("use run-account-headscale-checks.sh --grants")
	}
	if err := config.Update(t.Context(), f.db, func(cfg *config.Settings) error {
		cfg.IDConnect = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, user := range []string{"native-grant-host", "native-grant-viewer"} {
		if _, err := f.service.Accounts.CreateAdmin(t.Context(), accounts.NewAccount{Username: user, Password: password}); err != nil {
			t.Fatal(err)
		}
	}
	open := func(name string) *nativeProcess {
		t.Helper()
		device := startNative(t, helper, "", name)
		device.require(t, "account.server.set", map[string]string{"url": f.url, "fingerprint": fingerprint}, nil)
		device.login(t, name)
		return device
	}
	host, viewer := open("native-grant-host"), open("native-grant-viewer")

	listener, _, port := openEchoListeners(t)
	host.require(t, "account.host.set", kernel.HostStatus{Sharing: true, Port: port, LAN: []string{}}, nil)
	hostState := awaitNative(t, host, func(s kernel.Snapshot) bool {
		return platformOnline(s, 0) && s.IDConnect != nil && s.IDConnect.Available && s.IDConnect.Code != ""
	})
	viewerState := awaitNative(t, viewer, func(s kernel.Snapshot) bool { return platformOnline(s, 0) })
	if viewerState.Account.ID == hostState.Account.ID || peerPresent(viewerState.Devices, hostState.Device.UUID, "", "") {
		t.Fatal("before authorization the installation was visible to another account")
	}

	requested := time.Now()
	var plan kernel.RoutePlan
	viewer.require(t, "account.routes", map[string]any{"nid": hostState.Device.NID, "ticketRelay": true}, &plan)
	if plan.Mode != "code" || len(plan.Routes) != 1 || plan.Routes[0].Kind != "line" ||
		plan.Routes[0].IP != hostState.Lines[0].IP || plan.Routes[0].Port != port {
		t.Fatal("native viewer did not receive the verified exact Headscale line")
	}
	line := plan.Routes[0]
	params := map[string]any{"line": line.Line, "ip": line.IP, "port": line.Port, "session": plan.Session}
	var opened kernel.OpenedLine
	for deadline := time.Now().Add(15 * time.Second); ; {
		if err := viewer.call("account.line.open", params, &opened); err == nil {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("timed out opening the authorized native line: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	address := net.JoinHostPort("127.0.0.1", fmt.Sprint(opened.LocalPort))
	hostExchange := make(chan error, 1)
	go func() {
		tcp, err := listener.Accept()
		if err != nil {
			hostExchange <- err
			return
		}
		defer tcp.Close()
		_ = tcp.SetDeadline(time.Now().Add(12 * time.Second))
		prefix := make([]byte, len(wire.ExchangePrefix))
		if _, err := io.ReadFull(tcp, prefix); err != nil || string(prefix) != wire.ExchangePrefix {
			hostExchange <- fmt.Errorf("invalid QDAX prefix on authorized line: %v", err)
			return
		}
		hostExchange <- exchangeHost(tcp, host, wire.ScopeDesktop, plan.Session)
	}()
	result := exchangeViewer(t, viewer, address, map[string]any{
		"mode": "code", "nid": hostState.Device.NID, "secret": hostState.IDConnect.Code, "session": plan.Session,
	})
	if result.Host == nil || result.Host.UUID != hostState.Device.UUID || result.Credential.Scope != wire.ScopeDesktop {
		t.Fatal("the native Headscale route did not authenticate the expected desktop host")
	}
	clear(result.Credential.Key)
	if err := <-hostExchange; err != nil {
		t.Fatal(err)
	}
	t.Logf("AC-08 request to authenticated QDAX over pinned Headscale: %s", time.Since(requested).Truncate(time.Millisecond))
	for _, side := range []struct {
		device *nativeProcess
		role   string
	}{{viewer, "viewer"}, {host, "host"}} {
		side.device.require(t, "session.begin", map[string]string{"session": plan.Session, "role": side.role, "route": "line"}, nil)
	}
	var state string
	if err := f.db.QueryRow("SELECT state FROM sessions WHERE id=? AND route='line'", plan.Session).Scan(&state); err != nil || state != "active" {
		t.Fatal("both native roles did not activate the granted line")
	}

	ended := time.Now()
	host.require(t, "session.end", map[string]any{"session": plan.Session, "result": "ok", "seconds": 1}, nil)
	awaitNative(t, viewer, func(s kernel.Snapshot) bool { return slices.Contains(s.EndedSessions, plan.Session) })
	awaitNative(t, host, func(s kernel.Snapshot) bool {
		return s.IDConnect != nil && s.IDConnect.Code != hostState.IDConnect.Code
	})
	for deadline := time.Now().Add(5 * time.Second); ; {
		conn, err := net.DialTimeout("tcp4", address, 200*time.Millisecond)
		if err != nil {
			break
		}
		_ = conn.Close()
		if time.Now().After(deadline) {
			t.Fatal("native account-line listener still accepted TCP after session.ended")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err := viewer.call("account.line.open", params, nil); err == nil {
		t.Fatal("the consumed session could reopen the old exact forward")
	}
	t.Logf("AC-08 end to revoked native line and rotated code: %s", time.Since(ended).Truncate(time.Millisecond))
}
