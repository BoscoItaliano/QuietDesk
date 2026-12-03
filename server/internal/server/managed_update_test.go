package server

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"quietdesk/account/managed"
	"quietdesk/account/wire"
	"quietdesk/server/internal/testclient"
)

func TestManagedUpdateApprovalPreflightAndOneTimePermit(t *testing.T) {
	f := newFixture(t, false)
	account, owner := organizationFixtureAccount(t, f, "updates-owner", "user")
	organizationFixtureAccount(t, f, "updates-outsider", "user")
	org := organizationCreate(t, owner, "Synthetic rollout")
	groupRequest := organizationCommand(t, "create-group", org, "")
	groupRequest.Name = "Synthetic Windows"
	group := organizationWrite(t, owner, groupRequest)
	invite := organizationCommand(t, "issue-deployment-invite", org, account.ID)
	invite.GroupID, invite.InviteCode, invite.MaxUses, invite.LifetimeMinutes = group, organizationToken(t), 2, 10
	inviteID := organizationWrite(t, owner, invite)

	enroll := func() (*testclient.Client, int64) {
		t.Helper()
		personal := f.device()
		personal.Device.Platform = "windows"
		f.logIn(personal, account.Username)
		machine := f.device()
		req := wire.ManagedMachineOwnerRequest{Action: wire.MachineReserve, ID: machine.Device.UUID,
			DeviceUUID: personal.Device.UUID, SignPub: machine.Device.SignPub}
		pending := signed[wire.ManagedMachineStatus](t, personal, http.MethodPost, wire.ManagedMachineOwnerPath, req, http.StatusOK)
		signed[wire.ManagedMachineStatus](t, machine, http.MethodPost, wire.ManagedMachineRuntimePath,
			wire.ManagedMachineRuntimeRequest{Version: pending.Version}, http.StatusOK)
		bound := signed[wire.ManagedMachineStatus](t, personal, http.MethodPost, wire.ManagedMachineOwnerPath,
			wire.ManagedMachineOwnerRequest{Action: wire.MachineConfirm, ID: req.ID, Version: pending.Version}, http.StatusOK)
		signed[wire.MachineEnrollmentReceipt](t, machine, http.MethodPost, wire.ManagedMachineEnrollmentPath,
			wire.MachineEnrollmentRequest{InviteID: inviteID, OrganizationID: org, GroupID: group, MachineID: req.ID,
				MachineVersion: bound.Version, InstallVersion: "0.7.71.132", Code: invite.InviteCode}, http.StatusOK)
		return machine, bound.Version
	}

	pilot, pilotVersion := enroll()
	follower, followerVersion := enroll()
	reportOnline := func(machine *testclient.Client, version int64) {
		t.Helper()
		signed[wire.ManagedMachineStatus](t, machine, http.MethodPost, wire.ManagedMachineRuntimePath,
			wire.ManagedMachineRuntimeRequest{Version: version, Role: wire.MachineAgent, HealthCapable: true}, http.StatusOK)
	}

	browser, stranger := newBrowser(f), newBrowser(f)
	browser.login("updates-owner", syntheticPass, "")
	stranger.login("updates-outsider", syntheticPass, "")
	path := "/me/organizations/" + org + "?view=updates"
	stranger.get(path, http.StatusNotFound)

	data := []byte("synthetic package metadata fixture; no executable")
	control, private := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(control, "SyntheticSetup"), data, 0600); err != nil {
		t.Fatal(err)
	}
	pkg := wire.ManagedUpdatePackage{Version: "0.7.72.133", SHA256: fmt.Sprintf("%x", sha256.Sum256(data)), Signer: strings.Repeat("a", 40)}
	start := time.Unix(f.now.Load(), 0).UTC().Truncate(time.Minute).Add(time.Minute)
	create := func() string {
		t.Helper()
		form := organizationForm(t, browser.get(path, http.StatusOK).body, "approve")
		form.Set("group", group)
		form.Add("target", pilot.Device.UUID)
		form.Add("target", follower.Device.UUID)
		form.Set("pilot", pilot.Device.UUID)
		form.Set("version", pkg.Version)
		form.Set("sha256", pkg.SHA256)
		form.Set("signer", pkg.Signer)
		form.Set("confirmed", "yes")
		form.Set("start", start.Format("2006-01-02T15:04"))
		form.Set("end", start.Add(time.Hour).Format("2006-01-02T15:04"))
		browser.post(path, form, http.StatusSeeOther)
		browser.post(path, form, http.StatusSeeOther)
		return form.Get("rollout")
	}
	request := func(machine *testclient.Client, binding int64, id, action string) wire.ManagedUpdateReply {
		t.Helper()
		req := wire.ManagedUpdateRequest{Rollout: id, Binding: binding, Action: action, Package: &pkg}
		return signed[wire.ManagedUpdateReply](t, machine, http.MethodPost, wire.ManagedUpdatePath, req, http.StatusOK)
	}

	id := create()
	request(follower, followerVersion, id, "ready")
	bad := pkg
	bad.Version, bad.Signer = "0.7.73.134", strings.Repeat("b", 40)
	fail(t, pilot, http.MethodPost, wire.ManagedUpdatePath, wire.ManagedUpdateRequest{Rollout: id, Binding: pilotVersion,
		Action: "ready", Package: &bad}, wire.CodeBadRequest)
	if got := request(pilot, pilotVersion, id, "ready"); got.State != "ready" || got.Package != pkg {
		t.Fatalf("unexpected preflight: %+v", got)
	}
	reportOnline(pilot, pilotVersion)
	if got := request(pilot, pilotVersion, id, "claim"); got.Permit {
		t.Fatal("claim opened outside the window")
	}
	f.now.Store(start.Unix())
	reportOnline(pilot, pilotVersion)
	if got := request(pilot, pilotVersion, id, "claim"); !got.Permit || got.State != "running" || got.PermitSeconds != 60 {
		t.Fatalf("missing permit: %+v", got)
	}
	if got := request(pilot, pilotVersion, id, "claim"); got.Permit {
		t.Fatal("duplicate claim opened a second installation")
	}
	request(pilot, pilotVersion, id, "failed")
	request(pilot, pilotVersion, id, "failed")
	advance := func(status int) {
		t.Helper()
		form := organizationForm(t, browser.get(path, http.StatusOK).body, "advance")
		browser.post(path, form, status)
		if status == http.StatusSeeOther {
			browser.post(path, form, status)
		}
	}
	if body := browser.get(path, http.StatusOK).body; !strings.Contains(body, "已停止") {
		t.Fatal("failed pilot did not stop the plan")
	}
	if got := request(follower, followerVersion, id, "claim"); got.Permit {
		t.Fatal("follower received a permit after pilot failed")
	}

	id = create()
	request(pilot, pilotVersion, id, "ready")
	request(follower, followerVersion, id, "ready")
	advance(http.StatusConflict)
	if got := request(pilot, pilotVersion, id, "claim"); !got.Permit {
		t.Fatalf("pilot retry: %+v", got)
	}
	request(pilot, pilotVersion, id, "succeeded")
	advance(http.StatusSeeOther)
	if got := request(follower, followerVersion, id, "claim"); got.Permit || got.State != "ready" {
		t.Fatalf("offline device must stay resumable: %+v", got)
	}
	reportOnline(follower, followerVersion)

	local := managed.LocalUpdateRequest{ID: "synthetic-local-request", ManagedUpdateRequest: wire.ManagedUpdateRequest{
		Rollout: id, Action: "claim", Package: &pkg}}
	if err := managed.Write(filepath.Join(control, managed.UpdateRequestFile), local); err != nil {
		t.Fatal(err)
	}
	calls := 0
	for range 2 {
		err := managed.ProcessUpdate(control, private, followerVersion, func(req wire.ManagedUpdateRequest) (wire.ManagedUpdateReply, error) {
			calls++
			return signed[wire.ManagedUpdateReply](t, follower, http.MethodPost, wire.ManagedUpdatePath, req, http.StatusOK), nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	var reply managed.LocalUpdateReply
	if err := managed.Read(filepath.Join(private, managed.UpdateReplyFile), &reply); err != nil || calls != 1 || !reply.Permit {
		t.Fatalf("resumed request: %+v, calls %d, err %v", reply, calls, err)
	}
	request(follower, followerVersion, id, "succeeded")
	if body := browser.get(path, http.StatusOK).body; !strings.Contains(body, "已完成") {
		t.Fatal("successful rollout was not completed")
	}

	id = create()
	request(pilot, pilotVersion, id, "ready")
	if got := request(pilot, pilotVersion, id, "claim"); got.Permit || got.State != "ready" {
		t.Fatalf("previous success reopened installation or gave false current success: %+v", got)
	}
	if got := request(pilot, pilotVersion, id, "confirm"); got.Permit || got.State != "succeeded" {
		t.Fatalf("an already installed version was not recorded: %+v", got)
	}
}
