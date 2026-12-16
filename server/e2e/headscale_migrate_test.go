//go:build headscale

package e2e

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/headscale"
	"quietdesk/server/internal/lines"
)

func TestRealHeadscaleInstanceMigration(t *testing.T) {
	helper := os.Getenv("QUIETDESK_ACCOUNT_HELPER")
	sourceURL, sourceKey := os.Getenv("QUIETDESK_HEADSCALE_URL"), os.Getenv("QUIETDESK_HEADSCALE_KEY")
	targetURL, targetKey := os.Getenv("QUIETDESK_HEADSCALE_MIGRATION_URL"), os.Getenv("QUIETDESK_HEADSCALE_MIGRATION_KEY")
	if helper == "" || sourceURL == "" || sourceKey == "" || targetURL == "" || targetKey == "" {
		t.Fatal("use run-account-headscale-checks.sh --migrate")
	}
	f := runServer(t)
	ctx := t.Context()
	source := installMigrationNetwork(t, f, "Migration source", sourceURL, sourceKey)
	const owner = "migration-owner"
	account, err := f.service.Accounts.CreateAdmin(ctx, accounts.NewAccount{Username: owner, Password: password})
	if err != nil {
		t.Fatal(err)
	}
	host := startNative(t, helper, f.url, "Migration host")
	listener, _, port := openEchoListeners(t)
	echoes := servePersonalAuthenticatedEcho(listener, host)
	host.require(t, "account.host.set", kernel.HostStatus{Sharing: true, Port: port, LAN: []string{}}, nil)
	host.login(t, owner)
	viewer := startNative(t, helper, f.url, "Migration viewer")
	viewer.login(t, owner)
	hostBefore := awaitNative(t, host, func(s kernel.Snapshot) bool { return platformOnInstance(s, sourceURL, 1) })
	viewerBefore := awaitNative(t, viewer, func(s kernel.Snapshot) bool { return platformOnInstance(s, sourceURL, 1) })
	t.Log("Both devices connected to the original instance")
	assertPersonalEcho(t, viewer, hostBefore.Device.UUID, awaitLinePlan(t, viewer, hostBefore.Device.UUID, "platform").Routes[0], echoes)
	var oldUser string
	if err := f.db.QueryRowContext(ctx, "SELECT hs_user_name FROM account_hs WHERE account_id=? AND instance_id=?", account.ID, source.ID).Scan(&oldUser); err != nil {
		t.Fatal(err)
	}
	if err := f.service.Lines.SetDrain(ctx, source.ID, true); err != nil {
		t.Fatal(err)
	}
	cached := awaitLinePlan(t, viewer, hostBefore.Device.UUID, "platform").Routes[0]
	assertPersonalEcho(t, viewer, hostBefore.Device.UUID, cached, echoes)
	if _, err := f.service.Lines.SetInstanceEnabled(ctx, source.ID, false); err != nil {
		t.Fatal(err)
	}
	for _, app := range []*nativeProcess{host, viewer} {
		awaitNative(t, app, func(s kernel.Snapshot) bool {
			return len(s.Lines) == 1 && s.Lines[0].State == "unavailable" && s.Lines[0].IP == ""
		})
	}
	err = viewer.call("account.line.open", map[string]any{"line": cached.Line, "ip": cached.IP, "port": cached.Port}, nil)
	if failure, ok := err.(kernel.Error); !ok || failure.Code != "no_route" {
		t.Fatalf("expected no route to the cached endpoint on the disabled instance, got %v", err)
	}
	if restored, err := f.service.Lines.SetInstanceEnabled(ctx, source.ID, true); err != nil || !restored.Drain {
		t.Fatal("failed to restore the drained instance", err)
	}
	assertPersonalEcho(t, viewer, hostBefore.Device.UUID, awaitLinePlan(t, viewer, hostBefore.Device.UUID, "platform").Routes[0], echoes)
	t.Log("Drain kept existing connectivity, disable blocked the cached route, and re-enable restored authenticated traffic")
	target := installMigrationNetwork(t, f, "Migration target", targetURL, targetKey)
	const otherOwner = "migration-isolation"
	otherAccount, err := f.service.Accounts.CreateAdmin(ctx, accounts.NewAccount{Username: otherOwner, Password: password})
	if err != nil {
		t.Fatal(err)
	}
	outsider := startNative(t, helper, f.url, "Migration isolated account")
	outsider.login(t, otherOwner)
	outsiderBefore := awaitNative(t, outsider, func(s kernel.Snapshot) bool { return platformOnInstance(s, targetURL, 0) })
	t.Log("A new account bypassed the drained source")
	var assigned string
	if err := f.db.QueryRowContext(ctx, "SELECT instance_id FROM account_hs WHERE account_id=?", otherAccount.ID).Scan(&assigned); err != nil || assigned != target.ID {
		t.Fatal("draining instance received a new account")
	}
	start := time.Now()
	if committed, err := f.service.Lines.Migrate(ctx, account.ID, source.ID, target.ID); !committed || err != nil {
		t.Fatalf("migrate: committed=%t error=%v", committed, err)
	}
	t.Log("Server verified the target policy and switched the account assignment")
	hostAfter := awaitNative(t, host, func(s kernel.Snapshot) bool { return platformOnInstance(s, targetURL, 1) })
	viewerAfter := awaitNative(t, viewer, func(s kernel.Snapshot) bool { return platformOnInstance(s, targetURL, 1) })
	if hostBefore.Device.UUID != hostAfter.Device.UUID || viewerBefore.Device.UUID != viewerAfter.Device.UUID {
		t.Fatal("migrating changed device identities")
	}
	assertPersonalEcho(t, viewer, hostAfter.Device.UUID, awaitLinePlan(t, viewer, hostAfter.Device.UUID, "platform").Routes[0], echoes)
	outsiderAfter := awaitNative(t, outsider, func(s kernel.Snapshot) bool { return platformOnInstance(s, targetURL, 0) })
	if peerPresent(viewerAfter.Devices, outsiderBefore.Device.UUID, "", "") || peerPresent(outsiderAfter.Devices, hostAfter.Device.UUID, "", "") {
		t.Fatal("new instance exposed a cross-account device")
	}
	var plan kernel.RoutePlan
	if err := outsider.call("account.routes", map[string]string{"uuid": hostAfter.Device.UUID}, &plan); err == nil {
		t.Fatal("unrelated account got a route to the migrated host")
	}
	oldControl := headscale.New(sourceURL, sourceKey)
	awaitOldHeadscaleCleanup(t, ctx, oldControl, oldUser)
	t.Logf("Two signed devices migrated, exchanged QDAX and echoed over the destination; old Headscale membership removed in %s", time.Since(start).Truncate(time.Millisecond))
}

func installMigrationNetwork(t *testing.T, f fixture, name, origin, managementKey string) lines.Instance {
	t.Helper()
	installed, err := f.service.Lines.UpsertInstance(t.Context(), lines.InstanceConfig{
		APIKey: managementKey, Instance: lines.Instance{Name: name, ControlURL: origin, Enabled: true, MaxAccounts: 8, MaxNodes: 16},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	return installed
}

func platformOnInstance(snapshot kernel.Snapshot, origin string, peerCount int) bool {
	return platformOnline(snapshot, peerCount) && slices.ContainsFunc(snapshot.Lines, func(line kernel.LineSnapshot) bool {
		return line.ID == "platform" && line.ControlURL == origin
	})
}

func awaitOldHeadscaleCleanup(t *testing.T, ctx context.Context, service headscale.Client, username string) {
	t.Helper()
	for deadline := time.Now().Add(12 * time.Second); time.Now().Before(deadline); {
		users, err := service.Users(ctx, username)
		if err != nil {
			t.Fatal("could not inspect isolated old Headscale membership")
		}
		if len(users) == 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("old Headscale membership remained after both devices migrated")
}
