package e2e

import (
	"crypto/rand"
	"fmt"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/kernel/nodetest"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/headscale"
	"quietdesk/server/internal/lines"
	"quietdesk/server/internal/testheadscale"
)

func TestSignedKernelsRetainOfflineNodesAndRollBackMigration(t *testing.T) {
	ctx := t.Context()
	f, pin := pinnedAccountFixture(t)
	if err := config.Update(ctx, f.db, func(settings *config.Settings) error {
		settings.PersonalLines = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	source, target := testheadscale.New(), testheadscale.New()
	t.Cleanup(source.Close)
	t.Cleanup(target.Close)
	install := func(name string, fixture *testheadscale.Fake) lines.Instance {
		t.Helper()
		instance, err := f.service.Lines.UpsertInstance(ctx, lines.InstanceConfig{APIKey: testheadscale.APIKey,
			Instance: lines.Instance{Name: name, ControlURL: fixture.URL, Enabled: true, MaxAccounts: 5, MaxNodes: 16}}, false)
		if err != nil {
			t.Fatal(err)
		}
		return instance
	}
	original := install("Source", source)
	const username = "migration-test-owner"
	owner, err := f.service.Accounts.CreateAdmin(ctx, accounts.NewAccount{Username: username, Password: password})
	if err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().Add(14 * 24 * time.Hour).Unix()
	const alternativeOrigin = "https://migration-backup.example.test"
	if err := f.service.Lines.PutPersonal(ctx, auth.Actor{AccountID: owner.ID}, lines.PersonalInput{
		Kind: lines.PersonalHeadscale, Enrollment: "shared_key", Name: "Alternate", ControlURL: alternativeOrigin,
		SharedKey: "fixture-secret-not-a-real-provider-key", CredentialExpiresAt: &expiry,
	}); err != nil {
		t.Fatal(err)
	}
	listing, err := f.service.Lines.ListPersonal(ctx, owner.ID)
	if err != nil || len(listing.Lines) != 1 {
		t.Fatal("missing personal alternate")
	}
	alternative := listing.Lines[0].ID
	const hostIP, viewerIP = "100.64.0.41", "100.64.0.42"
	open := func(name, platform, ip, username string) (*kernel.Kernel, *nodetest.Controller) {
		t.Helper()
		var key [32]byte
		rand.Read(key[:])
		defer clear(key[:])
		nodes := nodetest.New(ip)
		app, err := kernel.Open(kernel.Options{StateDir: filepath.Join(t.TempDir(), "account"), StorageKey: key[:],
			Foreground: true, AllowLoopbackHTTP: true, Nodes: nodes, Clock: quickPoll{},
			LocalPrefixes: func() []netip.Prefix { return nil },
			Device: kernel.DeviceMetadata{Name: name, Platform: platform, AppVersion: "0.8.0",
				Caps: []string{"host", "viewer", "qdax1", "scope-full1"}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(app.Close)
		if _, err := app.SetServer(ctx, f.url, pin); err != nil {
			t.Fatal(err)
		}
		if err := app.LoginPassword(kernel.PasswordLogin{Username: username, Password: password}); err != nil {
			t.Fatal(err)
		}
		return app, nodes
	}
	host, hostNodes := open("Migration host", "macos", hostIP, username)
	viewer, viewerNodes := open("Migration viewer", "ios", viewerIP, username)
	viewerNodes.SetPeer(netip.MustParseAddr(hostIP), true)
	if err := host.SetHost(kernel.HostStatus{Sharing: true, Port: 5908}); err != nil {
		t.Fatal(err)
	}
	waitLine := func(stage string, app *kernel.Kernel, origin string) kernel.Snapshot {
		t.Helper()
		var latest kernel.Snapshot
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
			latest = app.Snapshot()
			if slices.ContainsFunc(latest.Lines, func(line kernel.LineSnapshot) bool {
				return line.ID == lines.Platform && line.ControlURL == origin && line.State == "running"
			}) {
				return latest
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("%s did not start the assigned platform route: origin=%s lines=%v", stage, origin, latest.Lines)
		return latest
	}
	oldHost, oldViewer := waitLine("initial host", host, source.URL), waitLine("initial viewer", viewer, source.URL)
	var user string
	if err := f.db.QueryRowContext(ctx, "SELECT hs_user_name FROM account_hs WHERE account_id=?", owner.ID).Scan(&user); err != nil {
		t.Fatal(err)
	}
	hname, vname := fmt.Sprintf("qd-%d", oldHost.Device.NID), fmt.Sprintf("qd-%d", oldViewer.Device.NID)
	source.AddNode(user, hname, hostIP)
	source.AddNode(user, vname, viewerIP)
	waitSnapshot(t, viewer, func(kernel.Snapshot) bool {
		plan, err := viewer.Routes(oldHost.Device.UUID)
		return err == nil && len(plan.Routes) == 2 && plan.Routes[0].Line == alternative && plan.Routes[1].Line == lines.Platform
	})
	destination := install("Target", target)
	if err := f.service.Lines.SetDrain(ctx, original.ID, true); err != nil {
		t.Fatal(err)
	}
	const newUsername = "new-during-drain"
	_, err = f.service.Accounts.CreateAdmin(ctx, accounts.NewAccount{Username: newUsername, Password: password})
	if err != nil {
		t.Fatal(err)
	}
	newViewer, _ := open("New account during drain", "macos", "100.64.0.43", newUsername)
	waitLine("new account after drain", newViewer, target.URL)
	migrate := func() {
		t.Helper()
		if changed, err := f.service.Lines.Migrate(ctx, owner.ID, original.ID, destination.ID); !changed || err != nil {
			t.Fatalf("migration committed=%t: %v", changed, err)
		}
	}
	migrate()
	waitSnapshot(t, viewer, func(kernel.Snapshot) bool {
		plan, err := viewer.Routes(oldHost.Device.UUID)
		if err != nil || len(plan.Routes) != 1 || plan.Routes[0].Line != alternative {
			return false
		}
		port, err := viewer.LineOpen(alternative, hostIP, 5908)
		if err == nil {
			_ = viewer.LineClose(int(port.LocalPort))
		}
		return err == nil
	})
	if err := viewer.SetForeground(false); err != nil {
		t.Fatal(err)
	}
	waitLine("first migration", host, target.URL)
	target.AddNode(user, hname, hostIP)
	sourceManagement := headscale.New(source.URL, testheadscale.APIKey)
	verifyOld := func(host, viewer bool) {
		t.Helper()
		awaitMigrationCondition(t, "old membership", func() bool {
			nodes, err := sourceManagement.Nodes(ctx, user)
			return err == nil && slices.ContainsFunc(nodes, func(n headscale.Node) bool { return n.Name == hname }) == host &&
				slices.ContainsFunc(nodes, func(n headscale.Node) bool { return n.Name == vname }) == viewer
		})
	}
	verifyOld(false, true)
	progress, err := f.service.Lines.Migrations(ctx)
	if err != nil || len(progress) != 1 || progress[0].Moved != 1 || progress[0].Retained != 1 {
		t.Fatalf("lost migration progress: %v %v", progress, err)
	}
	if changed, err := f.service.Lines.Rollback(ctx, owner.ID); !changed || err != nil {
		t.Fatalf("rollback committed=%t: %v", changed, err)
	}
	waitLine("rollback host", host, source.URL)
	source.AddNode(user, hname, hostIP)
	if err := viewer.SetForeground(true); err != nil {
		t.Fatal(err)
	}
	waitLine("rollback viewer", viewer, source.URL)
	waitSnapshot(t, viewer, func(kernel.Snapshot) bool {
		plan, err := viewer.Routes(oldHost.Device.UUID)
		return err == nil && len(plan.Routes) == 2
	})
	if !slices.ContainsFunc(hostNodes.Calls(), func(call nodetest.Call) bool {
		return call.Operation == "login" && call.Origin == target.URL
	}) || !slices.ContainsFunc(hostNodes.Calls(), func(call nodetest.Call) bool {
		return call.Operation == "remove" && call.Line == lines.Platform
	}) {
		t.Fatal("kernel did not replace its public line on assignment change")
	}
	awaitMigrationCondition(t, "rolled-back target user cleanup", func() bool {
		u, err := headscale.New(target.URL, testheadscale.APIKey).Users(ctx, user)
		return err == nil && len(u) == 0
	})
	if err := viewer.SetForeground(false); err != nil {
		t.Fatal(err)
	}
	migrate()
	waitLine("second migration host", host, target.URL)
	target.AddNode(user, hname, hostIP)
	verifyOld(false, true)
	if err := viewer.SetForeground(true); err != nil {
		t.Fatal(err)
	}
	waitLine("second migration offline viewer", viewer, target.URL)
	target.AddNode(user, vname, viewerIP)
	awaitMigrationCondition(t, "source account cleanup", func() bool {
		u, err := sourceManagement.Users(ctx, user)
		return err == nil && len(u) == 0
	})
	if strings.Contains(source.Policy(), user) {
		awaitMigrationCondition(t, "source ACL cleanup", func() bool { return !strings.Contains(source.Policy(), user) })
	}
}

func awaitMigrationCondition(t *testing.T, label string, ready func() bool) {
	t.Helper()
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); {
		if ready() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", label)
}
