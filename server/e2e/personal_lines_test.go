package e2e

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/kernel/nodetest"
	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/lines"
	"quietdesk/server/internal/testheadscale"
)

type sharedKeyNodes struct {
	*nodetest.Controller
	key          string
	personalPeer atomic.Bool
}

func (n *sharedKeyNodes) Login(line, key string) (kernel.NodeStatus, error) {
	if line != lines.Platform && key != n.key {
		return kernel.NodeStatus{}, errors.New("personal node did not receive the configured shared key")
	}
	return n.Controller.Login(line, key)
}

func (n *sharedKeyNodes) PeerOnline(line string, ip netip.Addr) (bool, bool, error) {
	if line != lines.Platform && !n.personalPeer.Load() {
		return false, false, nil
	}
	return n.Controller.PeerOnline(line, ip)
}

func TestPersonalSharedKeySignedKernels(t *testing.T) {
	ctx := t.Context()
	f, fingerprint := pinnedAccountFixture(t)
	if err := config.Update(ctx, f.db, func(settings *config.Settings) error {
		settings.PersonalLines = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	public := testheadscale.New()
	t.Cleanup(public.Close)
	if _, err := f.service.Lines.UpsertInstance(ctx, lines.InstanceConfig{APIKey: testheadscale.APIKey,
		Instance: lines.Instance{Name: "Synthetic public fixture", ControlURL: public.URL, Enabled: true, MaxAccounts: 8, MaxNodes: 16},
	}, false); err != nil {
		t.Fatal(err)
	}

	const username = "personal-kernel-fixture"
	const sharedKey = "synthetic-kernel-shared-enrollment"
	const origin = "https://personal.example.test"
	const hostIP = "100.64.0.8"
	const viewerIP = "100.64.0.9"
	const port = 5908
	account, err := f.service.Accounts.CreateAdmin(ctx, accounts.NewAccount{Username: username, Password: password})
	if err != nil {
		t.Fatal(err)
	}

	open := func(name, ip string) (*kernel.Kernel, *sharedKeyNodes) {
		t.Helper()
		var key [32]byte
		if _, err := rand.Read(key[:]); err != nil {
			t.Fatal(err)
		}
		nodes := &sharedKeyNodes{Controller: nodetest.New(ip), key: sharedKey}
		client, err := kernel.Open(kernel.Options{
			StateDir: filepath.Join(t.TempDir(), "account"), StorageKey: key[:], Foreground: true, AllowLoopbackHTTP: true,
			Nodes: nodes, Clock: quickPoll{}, LocalPrefixes: func() []netip.Prefix { return nil },
			Device: kernel.DeviceMetadata{Name: name, Platform: "macos", Model: "Fixture", AppVersion: "0.8.0",
				OSVersion: "14", Caps: []string{"host", "viewer", "qdax1", "scope-full1"}},
		})
		if err != nil {
			t.Fatalf("open %s: %s", name, kernel.PublicError(err).Message)
		}
		t.Cleanup(client.Close)
		if result, err := client.SetServer(ctx, f.url, fingerprint); err != nil || result.NeedsPin {
			t.Fatalf("set pinned account server for %s: %v", name, err)
		}
		if err := client.LoginPassword(kernel.PasswordLogin{Username: username, Password: password}); err != nil {
			t.Fatalf("start signed login for %s: %v", name, err)
		}
		return client, nodes
	}

	host, hostNodes := open("Synthetic personal host", hostIP)
	viewer, viewerNodes := open("Synthetic personal viewer", viewerIP)
	if err := host.SetHost(kernel.HostStatus{Sharing: true, Port: port}); err != nil {
		t.Fatal(err)
	}
	// Both overlay networks use the same address range; membership is scoped to a line.
	viewerNodes.SetPeer(netip.MustParseAddr(hostIP), true)
	viewerNodes.personalPeer.Store(true)

	running := func(snapshot kernel.Snapshot, line, address string) bool {
		return slices.ContainsFunc(snapshot.Lines, func(status kernel.LineSnapshot) bool {
			return status.ID == line && status.State == "running" && status.IP == address
		})
	}
	hostState := waitSnapshot(t, host, func(s kernel.Snapshot) bool {
		return s.Phase == kernel.LoggedIn && s.Server.Features.PersonalLines && running(s, lines.Platform, hostIP)
	})
	viewerState := waitSnapshot(t, viewer, func(s kernel.Snapshot) bool {
		return s.Phase == kernel.LoggedIn && s.Server.Features.PersonalLines && running(s, lines.Platform, viewerIP)
	})
	var publicUser string
	if err := f.db.QueryRowContext(ctx, "SELECT hs_user_name FROM account_hs WHERE account_id=?", account.ID).Scan(&publicUser); err != nil {
		t.Fatal(err)
	}
	public.AddNode(publicUser, fmt.Sprintf("qd-%d", hostState.Device.NID), hostIP)
	public.AddNode(publicUser, fmt.Sprintf("qd-%d", viewerState.Device.NID), viewerIP)

	waitSnapshot(t, viewer, func(s kernel.Snapshot) bool {
		plan, err := viewer.Routes(hostState.Device.UUID)
		return err == nil && len(plan.Routes) == 1 && plan.Routes[0].Line == lines.Platform
	})

	var previousSeq int64
	if err := f.db.QueryRowContext(ctx, "SELECT COALESCE(MAX(seq),0) FROM events WHERE account_id=?", account.ID).Scan(&previousSeq); err != nil {
		t.Fatal(err)
	}
	actor := auth.Actor{AccountID: account.ID}
	expiry := time.Now().Add(14 * 24 * time.Hour).Unix()
	if err := f.service.Lines.PutPersonal(ctx, actor, lines.PersonalInput{
		Kind: lines.PersonalHeadscale, Enrollment: "shared_key", Name: "Synthetic shared-key network",
		ControlURL: origin, SharedKey: sharedKey, CredentialExpiresAt: &expiry,
	}); err != nil {
		t.Fatal(err)
	}
	owned, err := f.service.Lines.ListPersonal(ctx, account.ID)
	if err != nil || len(owned.Lines) != 1 {
		t.Fatalf("configured shared-key line not listed: %v", err)
	}
	id := owned.Lines[0].ID
	var eventCount int
	if err := f.db.QueryRowContext(ctx, `SELECT count(*) FROM events
		WHERE account_id=? AND seq>? AND type=? AND device_uuid IS NULL`,
		account.ID, previousSeq, wire.EventLinesChanged).Scan(&eventCount); err != nil || eventCount != 1 {
		t.Fatalf("personal change did not publish one account-wide lines.changed event: count=%d, err=%v", eventCount, err)
	}

	devices := []struct {
		client  *kernel.Kernel
		nodes   *sharedKeyNodes
		address string
	}{{host, hostNodes, hostIP}, {viewer, viewerNodes, viewerIP}}
	for _, peer := range devices {
		waitSnapshot(t, peer.client, func(s kernel.Snapshot) bool { return running(s, id, peer.address) })
		if !slices.ContainsFunc(peer.nodes.Calls(), func(call nodetest.Call) bool {
			return call.Operation == "login" && call.Line == id && call.Origin == origin
		}) {
			t.Fatal("a signed device did not install the shared key on the correct control server")
		}
	}

	var plan kernel.RoutePlan
	waitSnapshot(t, viewer, func(s kernel.Snapshot) bool {
		var err error
		plan, err = viewer.Routes(hostState.Device.UUID)
		return err == nil && len(plan.Routes) == 2
	})
	wantPersonal := kernel.Route{Kind: "line", Line: id, IP: hostIP, Port: port}
	wantPlatform := kernel.Route{Kind: "line", Line: lines.Platform, IP: hostIP, Port: port}
	if plan.Target.UUID != hostState.Device.UUID || plan.Routes[0] != wantPersonal || plan.Routes[1] != wantPlatform {
		t.Fatalf("personal line did not precede the verified public route: %+v", plan.Routes)
	}

	viewerNodes.personalPeer.Store(false)
	after, err := viewer.Routes(hostState.Device.UUID)
	if err != nil || len(after.Routes) != 1 || after.Routes[0] != wantPlatform {
		t.Fatalf("missing personal peer did not leave only the public route: %+v (%v)", after.Routes, err)
	}
	if _, err := viewer.LineOpen(id, hostIP, port); kernel.PublicError(err).Code != "no_route" {
		t.Fatal("personal forward opened after the peer left that line")
	}

	if err := f.service.Lines.DeletePersonal(ctx, actor, id); err != nil {
		t.Fatal(err)
	}
	for _, peer := range devices {
		waitSnapshot(t, peer.client, func(s kernel.Snapshot) bool {
			return s.Phase == kernel.LoggedIn && running(s, lines.Platform, peer.address) &&
				!slices.ContainsFunc(s.Lines, func(status kernel.LineSnapshot) bool { return status.ID == id })
		})
		calls := peer.nodes.Calls()
		logout := slices.IndexFunc(calls, func(call nodetest.Call) bool { return call.Operation == "logout" && call.Line == id })
		remove := slices.IndexFunc(calls, func(call nodetest.Call) bool { return call.Operation == "remove" && call.Line == id })
		if logout < 0 || remove <= logout {
			t.Fatal("both devices must log out the deleted line before removing it")
		}
	}
	if strings.Contains(f.logs.String(), sharedKey) {
		t.Fatal("account service emitted the shared key")
	}
}
