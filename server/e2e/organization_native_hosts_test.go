package e2e

import (
	"crypto/rand"
	"net/netip"
	"path/filepath"
	"slices"
	"testing"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/presence"
)

func TestOrganizationWindowsAndroidSignedRegistrationAndAdmission(t *testing.T) {
	f, pin := pinnedAccountFixture(t)
	ctx := t.Context()
	login := func(platform string) (*kernel.Kernel, auth.Actor, uint64) {
		t.Helper()
		name := "organization-" + platform
		orgPasswordAccount(t, f, name)
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			t.Fatal(err)
		}
		k, err := kernel.Open(kernel.Options{
			StateDir: filepath.Join(t.TempDir(), "account"), StorageKey: key, Clock: quickPoll{}, Foreground: true,
			Device: kernel.DeviceMetadata{Name: name, Platform: platform, AppVersion: "1.0", Caps: []string{
				"host", "viewer", "qdax1", "scope-full1", wire.OrganizationHostCapability, wire.OrganizationViewOnlyCapability,
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(k.Close)
		if _, err := k.SetServer(ctx, f.url, pin); err != nil {
			t.Fatal(err)
		}
		if err := k.LoginPassword(kernel.PasswordLogin{Username: name, Password: password}); err != nil {
			t.Fatal(err)
		}
		snapshot := waitSnapshot(t, k, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn })
		return k, auth.Actor{AccountID: snapshot.Account.ID, DeviceUUID: snapshot.Device.UUID}, snapshot.DirectoryEpoch
	}
	windows, owner, windowsEpoch := login("windows")
	android, admin, androidEpoch := login("android")
	write := func(actor auth.Actor, req wire.OrganizationWriteRequest) string {
		t.Helper()
		req.MutationID, _ = auth.NewUUID()
		reply, err := f.service.Organizations.Write(ctx, actor, req)
		if err != nil {
			t.Fatal(err)
		}
		return reply.ID
	}
	org := write(owner, wire.OrganizationWriteRequest{Action: "create", Name: "Synthetic Windows and Android team"})
	if _, err := android.RegisterOrganizationDevice(ctx, org, androidEpoch); err == nil {
		t.Fatal("nonmember registered in a different account's team")
	}
	invite, err := auth.RandomToken()
	if err != nil {
		t.Fatal(err)
	}
	write(owner, wire.OrganizationWriteRequest{Action: "issue-invite", OrganizationID: org, InviteCode: invite})
	write(admin, wire.OrganizationWriteRequest{Action: "accept", InviteCode: invite})
	write(owner, wire.OrganizationWriteRequest{Action: "set-role", OrganizationID: org, TargetID: admin.AccountID, Role: wire.OrganizationAdmin})
	if _, err := windows.RegisterOrganizationDevice(ctx, org, windowsEpoch+1); err == nil {
		t.Fatal("registration accepted a stale directory epoch")
	}
	type device struct {
		kernel  *kernel.Kernel
		actor   auth.Actor
		epoch   uint64
		machine string
	}
	devices := []device{{windows, owner, windowsEpoch, ""}, {android, admin, androidEpoch, ""}}
	for i := range devices {
		d := &devices[i]
		result, err := d.kernel.RegisterOrganizationDevice(ctx, org, d.epoch)
		if err != nil || !wire.ValidUUID(result.ID) {
			t.Fatalf("ordinary registration: %+v %v", result, err)
		}
		d.machine = result.ID
		port := 5908 + i
		address := []string{"192.168.71.12", "192.168.71.13"}[i]
		if err := d.kernel.SetHost(kernel.HostStatus{Sharing: true, Port: port,
			LAN: []string{address}, LANPrefixes: []netip.Prefix{netip.MustParsePrefix("192.168.71.0/24")}}); err != nil {
			t.Fatal(err)
		}
		var epoch int64
		if err := f.db.QueryRowContext(ctx, "SELECT presence_epoch FROM devices WHERE uuid=?", d.actor.DeviceUUID).Scan(&epoch); err != nil {
			t.Fatal(err)
		}
		waitIDCondition(t, "published team host "+address, func() bool {
			var ready bool
			_ = f.service.Presence.WithOnline(func(lookup presence.Lookup) error {
				host, ok := lookup(d.actor.AccountID, d.actor.DeviceUUID, epoch)
				ready = ok && host.Sharing && host.AccountDirect && int(host.Port) == port && slices.Contains(host.LAN, address)
				return nil
			})
			return ready
		})
	}
	profile := wire.OrganizationPermissionProfile{DenyControl: true}
	writePolicy := func(revision int64) {
		t.Helper()
		if _, err := windows.WriteOrganizationPolicy(ctx, wire.OrganizationPolicyWrite{OrganizationID: org, TargetID: org,
			Scope: "organization", IfRevision: revision, Profile: &profile}); err != nil {
			t.Fatal(err)
		}
	}
	writePolicy(0)
	for i, host := range devices {
		viewer := devices[1-i]
		ref := wire.OrganizationDeviceReference{OrganizationID: org, MachineID: host.machine, DirectoryEpoch: &viewer.epoch}
		plan, err := viewer.kernel.OrganizationRoutes(ctx, ref)
		if err != nil || plan.Target.UUID != host.actor.DeviceUUID || len(plan.Routes) != 1 {
			t.Fatalf("signed team route: %+v %v", plan, err)
		}
		req := wire.OrganizationGrantIssue{OrganizationID: org, MachineID: host.machine, ExpectedAudience: plan.Target.UUID,
			Action: wire.OrganizationDesktopAction, DirectoryEpoch: &viewer.epoch}
		vs, err := viewer.kernel.ViewerStartOrganization(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		hs, err := host.kernel.HostStart()
		if err != nil {
			t.Fatal(err)
		}
		h1, err := host.kernel.HostStep(ctx, hs.Session, vs.Send)
		if err != nil {
			t.Fatal(err)
		}
		v2, err := viewer.kernel.ViewerStep(ctx, vs.Session, h1.Send)
		if err != nil {
			t.Fatal(err)
		}
		step, err := host.kernel.HostStep(ctx, hs.Session, v2.Send)
		d := step.Decision
		if err != nil || d == nil || d.Action != "confirm" || d.Scope != wire.ScopeDesktop || d.Policy == nil || !d.Policy.DenyControl {
			t.Fatalf("team exchange lost local approval or view-only policy: %+v %v", step, err)
		}
		id, _ := auth.NewUUID()
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			t.Fatal(err)
		}
		h2, err := host.kernel.HostFinish(hs.Session, true, &kernel.ExchangeCredential{ID: id, Key: key, Scope: d.Scope, ExpiresAt: d.ExpiresAt})
		if err != nil {
			t.Fatal(err)
		}
		result, err := viewer.kernel.ViewerStep(ctx, vs.Session, h2.Send)
		if err != nil || result.Result == nil || !result.Result.OK || !host.kernel.OrganizationCredentialStatus(ctx, id).OK {
			t.Fatalf("team viewer could not obtain a live desktop credential: %+v %v", result, err)
		}
		if _, err := f.service.Organizations.RevokeGrant(ctx, owner, wire.OrganizationGrantRevoke{OrganizationID: org, ID: d.OrganizationGrantID}); err != nil {
			t.Fatal(err)
		}
		if status := host.kernel.OrganizationCredentialStatus(ctx, id); status.OK || status.State != "revoked" {
			t.Fatalf("revoked credential: %+v", status)
		}
		if err := host.kernel.ReportOrganizationEnd(ctx, wire.OrganizationGrantEnd{ID: d.OrganizationGrantID}); err != nil {
			t.Fatal(err)
		}
		var ends int
		if err := f.db.QueryRow(`SELECT count(*) FROM audit WHERE correlation_id=? AND organization_id=?
			AND organization_resource=? AND action='organization.session.ended'`, d.OrganizationGrantID, org, host.machine).Scan(&ends); err != nil || ends != 1 {
			t.Fatalf("host end audit count %d: %v", ends, err)
		}
	}
	profile.RequireWatermark = true
	writePolicy(1)
	page, err := android.ListOrganizationDirectory(ctx, wire.OrganizationListRequest{OrganizationID: org, View: "team-devices"})
	if err != nil || len(page.Entries) != 2 {
		t.Fatalf("list: %+v %v", page, err)
	}
	for _, entry := range page.Entries {
		if entry.ID == devices[0].machine && entry.DesktopAccess != "unsupported" {
			t.Fatalf("watermark-required device offered access: %+v", entry)
		}
	}
	req := wire.OrganizationGrantIssue{OrganizationID: org, MachineID: devices[0].machine,
		Action: wire.OrganizationDesktopAction, ExpectedAudience: owner.DeviceUUID}
	if _, err := android.ViewerStartOrganization(ctx, req); kernel.PublicError(err).Code != string(wire.CodeOrganizationPolicyUnsupported) {
		t.Fatalf("mandatory watermark grant was not rejected at issue: %v", err)
	}
}
