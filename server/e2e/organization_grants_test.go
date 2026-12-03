package e2e

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/auth"
)

func orgPasswordAccount(t *testing.T, f fixture, name string) {
	t.Helper()
	if _, err := f.service.Accounts.CreateAdmin(t.Context(), accounts.NewAccount{Username: name, Password: password}); err != nil {
		t.Fatal(err)
	}
}

func writeOrgFixture(t *testing.T, f fixture, actor auth.Actor, req wire.OrganizationWriteRequest) string {
	t.Helper()
	id, err := auth.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	req.MutationID = id
	reply, err := f.service.Organizations.Write(t.Context(), actor, req)
	if err != nil {
		t.Fatal(err)
	}
	return reply.ID
}

func orgGrantTarget(t *testing.T, f fixture, host auth.Actor) wire.OrganizationGrantIssue {
	t.Helper()
	machine, err := kernel.NewMachineIdentity()
	if err != nil {
		t.Fatal(err)
	}
	req, err := machine.Reservation(host.DeviceUUID)
	if err != nil {
		t.Fatal(err)
	}
	status, err := f.service.Devices.ManageMachine(t.Context(), host, req)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := wire.DecodeB64U(req.SignPub)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Devices.ReportMachine(t.Context(), req.ID, pub, wire.ManagedMachineRuntimeRequest{Version: status.Version}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Devices.ManageMachine(t.Context(), host, wire.ManagedMachineOwnerRequest{
		Action: wire.MachineConfirm, ID: req.ID, Version: status.Version,
	}); err != nil {
		t.Fatal(err)
	}
	org := writeOrgFixture(t, f, host, wire.OrganizationWriteRequest{Action: "create", Name: "Disposable team"})
	writeOrgFixture(t, f, host, wire.OrganizationWriteRequest{Action: "assign-machine", OrganizationID: org, TargetID: req.ID})
	return wire.OrganizationGrantIssue{OrganizationID: org, MachineID: req.ID, Action: wire.OrganizationDesktopAction}
}

func orgGrantSetup(t *testing.T, f fixture, host, viewer auth.Actor) wire.OrganizationGrantIssue {
	t.Helper()
	target := orgGrantTarget(t, f, host)
	code, err := auth.RandomToken()
	if err != nil {
		t.Fatal(err)
	}
	writeOrgFixture(t, f, host, wire.OrganizationWriteRequest{Action: "issue-invite", OrganizationID: target.OrganizationID, InviteCode: code})
	writeOrgFixture(t, f, viewer, wire.OrganizationWriteRequest{Action: "accept", InviteCode: code})
	writeOrgFixture(t, f, host, wire.OrganizationWriteRequest{Action: "set-role", OrganizationID: target.OrganizationID, TargetID: viewer.AccountID, Role: wire.OrganizationAdmin})
	return target
}

type skewedOrganizationClock struct{ quickPoll }

func (skewedOrganizationClock) Now() time.Time { return time.Now().Add(7 * time.Minute) }

func TestOrganizationGrantKernel(t *testing.T) {
	f := runServer(t)
	for _, name := range []string{"org-host", "org-viewer", "org-wrong"} {
		orgPasswordAccount(t, f, name)
	}
	login := func(name string) (installation, auth.Actor) {
		k := openKernel(t, f.url, name, wire.OrganizationHostCapability)
		if err := k.LoginPassword(kernel.PasswordLogin{Username: name, Password: password}); err != nil {
			t.Fatal(err)
		}
		s := waitSnapshot(t, k.Kernel, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn && len(s.Devices) > 0 })
		return k, auth.Actor{AccountID: s.Account.ID, DeviceUUID: s.Device.UUID}
	}
	host, hostActor := login("org-host")
	host.Close()
	host.opts.Clock = skewedOrganizationClock{}
	skewedHost, err := kernel.Open(host.opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(skewedHost.Close)
	host.Kernel = skewedHost
	hostState := waitSnapshot(t, host.Kernel, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn && len(s.Devices) > 0 })
	viewer, viewerActor := login("org-viewer")
	wrong, wrongActor := login("org-wrong")
	req := orgGrantSetup(t, f, hostActor, viewerActor)
	legacy, err := host.ManagedHostAccess(t.Context())
	if err != nil || legacy.OrganizationID != req.OrganizationID || legacy.Required {
		t.Fatalf("signed host policy: %+v, %v", legacy, err)
	}
	policy, err := host.ManagedHostAccessAtEpoch(t.Context(), &hostState.DirectoryEpoch)
	if err != nil || policy.OrganizationID != legacy.OrganizationID || policy.Required != legacy.Required {
		t.Fatalf("signed host policy for current directory session: %+v, %v", policy, err)
	}
	staleEpoch := hostState.DirectoryEpoch + 1
	if _, err := host.ManagedHostAccessAtEpoch(t.Context(), &staleEpoch); kernel.PublicError(err) != kernel.ErrNotLogged {
		t.Fatalf("host policy accepted a different sign-in generation: %v", err)
	}
	if err := host.SetHost(kernel.HostStatus{Sharing: true, Port: 5908}); err != nil {
		t.Fatal(err)
	}

	start := func() (kernel.ExchangeStart, kernel.ExchangeStart, []byte) {
		t.Helper()
		vs, err := viewer.ViewerStartOrganization(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		wrongStart, err := wrong.HostStart()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := wrong.HostStep(t.Context(), wrongStart.Session, vs.Send); kernel.PublicError(err).Code != "handshake" {
			t.Fatal("wrong QDAX destination accepted organization hello", err)
		}
		hs, err := host.HostStart()
		if err != nil {
			t.Fatal(err)
		}
		h1, err := host.HostStep(t.Context(), hs.Session, vs.Send)
		if err != nil {
			t.Fatal(err)
		}
		v2, err := viewer.ViewerStep(t.Context(), vs.Session, h1.Send)
		if err != nil {
			t.Fatal(err)
		}
		return vs, hs, v2.Send
	}
	grant := func() wire.OrganizationGrant {
		t.Helper()
		g, err := f.service.Organizations.IssueGrant(t.Context(), viewerActor, req)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	grantCheck := func(g wire.OrganizationGrant) wire.OrganizationGrantCheck {
		return wire.OrganizationGrantCheck{Token: g.Token, SubjectAccount: viewerActor.AccountID,
			SubjectDevice: viewerActor.DeviceUUID, Action: wire.OrganizationDesktopAction}
	}
	refused := func(err error, want wire.ErrorCode) {
		t.Helper()
		var failure auth.Failure
		if !errors.As(err, &failure) || failure.Response.Error.Code != want {
			t.Fatalf("got %v, expected %s", err, want)
		}
	}
	g := grant()
	check := grantCheck(g)
	_, err = f.service.Organizations.CheckGrant(t.Context(), wrongActor, check)
	refused(err, wire.CodeDenied)
	bad := check
	bad.SubjectDevice = wrongActor.DeviceUUID
	_, err = f.service.Organizations.CheckGrant(t.Context(), hostActor, bad)
	refused(err, wire.CodeDenied)
	bad = check
	bad.Action = "files"
	_, err = f.service.Organizations.CheckGrant(t.Context(), hostActor, bad)
	refused(err, wire.CodeBadRequest)
	if _, err := f.service.Organizations.CheckGrant(t.Context(), hostActor, check); err != nil {
		t.Fatal(err)
	}
	_, err = f.service.Organizations.CheckGrant(t.Context(), hostActor, check)
	refused(err, wire.CodeDenied)
	g = grant()
	if _, err := f.db.Exec("UPDATE organization_grants SET expires_at=unixepoch() WHERE id=?", g.ID); err != nil {
		t.Fatal(err)
	}
	_, err = f.service.Organizations.CheckGrant(t.Context(), hostActor, grantCheck(g))
	refused(err, wire.CodeDenied)

	g = grant()
	if _, err := f.service.Organizations.CheckGrant(t.Context(), hostActor, grantCheck(g)); err != nil {
		t.Fatal(err)
	}
	if err := viewer.Logout(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := viewer.LoginPassword(kernel.PasswordLogin{Username: "org-wrong", Password: password}); err != nil {
		t.Fatal(err)
	}
	switched := waitSnapshot(t, viewer.Kernel, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn })
	if switched.Account.ID != wrongActor.AccountID {
		t.Fatal("viewer account did not switch")
	}
	if err := viewer.Logout(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := viewer.LoginPassword(kernel.PasswordLogin{Username: "org-viewer", Password: password}); err != nil {
		t.Fatal(err)
	}
	viewerState := waitSnapshot(t, viewer.Kernel, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn })
	status := wire.OrganizationGrantCheck{ID: g.ID, Action: wire.OrganizationDesktopAction}
	_, err = f.service.Organizations.CheckGrant(t.Context(), hostActor, status)
	refused(err, wire.CodeDenied)
	viewerActor.DeviceUUID = viewerState.Device.UUID

	deniedViewer, deniedHost, deniedV2 := start()
	disabled := false
	if _, err := host.SetSettings(kernel.SettingsPatch{AccountDirect: &disabled}); err != nil {
		t.Fatal(err)
	}
	rejected, err := host.HostStep(t.Context(), deniedHost.Session, deniedV2)
	if err != nil || rejected.Rejected == nil || rejected.Rejected.Reason != wire.ExchangeNotAllowed {
		t.Fatalf("local deny did not beat organization grant: %v", err)
	}
	deniedResult, err := viewer.ViewerStep(t.Context(), deniedViewer.Session, rejected.Send)
	if err != nil || deniedResult.Result == nil || deniedResult.Result.OK {
		t.Fatalf("local denial did not reach viewer: %v", err)
	}
	enabled := true
	if _, err := host.SetSettings(kernel.SettingsPatch{AccountDirect: &enabled}); err != nil {
		t.Fatal(err)
	}

	vs, hs, v2 := start()
	second, err := host.HostStep(t.Context(), hs.Session, v2)
	if err != nil || second.Decision == nil || second.Decision.Peer.AccountID != viewerActor.AccountID ||
		second.Decision.Scope != wire.ScopeDesktop || second.Decision.Action != "confirm" ||
		second.Decision.ExpiresInMS > wire.OrganizationGrantSeconds*1000 {
		t.Fatalf("bad kernel decision: %+v %v", second, err)
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	id, err := auth.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	h2, err := host.HostFinish(hs.Session, true, &kernel.ExchangeCredential{ID: id, Key: key, Scope: second.Decision.Scope, ExpiresAt: second.Decision.ExpiresAt})
	if err != nil {
		t.Fatal(err)
	}
	result, err := viewer.ViewerStep(t.Context(), vs.Session, h2.Send)
	if err != nil || result.Result == nil || !result.Result.OK || !host.OrganizationCredentialActive(t.Context(), id) {
		t.Fatalf("organization exchange did not produce a live credential: %v", err)
	}
	lateViewer, lateHost, lateV2 := start()
	late, err := host.HostStep(t.Context(), lateHost.Session, lateV2)
	if err != nil || late.Decision == nil {
		t.Fatalf("second grant did not reach confirmation: %v", err)
	}
	mutation, err := auth.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Organizations.Write(t.Context(), viewerActor, wire.OrganizationWriteRequest{
		Action: "leave", OrganizationID: req.OrganizationID, MutationID: mutation}); err != nil {
		t.Fatal(err)
	}
	if host.OrganizationCredentialActive(t.Context(), id) {
		t.Fatal("live credential survived membership removal")
	}
	lateID, err := auth.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	lateFinish, err := host.HostFinish(lateHost.Session, true, &kernel.ExchangeCredential{
		ID: lateID, Key: key, Scope: late.Decision.Scope, ExpiresAt: late.Decision.ExpiresAt,
	})
	if err != nil || lateFinish.Rejected == nil {
		t.Fatalf("membership removal during local confirmation did not fence credential issuance: %v", err)
	}
	lateResult, err := viewer.ViewerStep(t.Context(), lateViewer.Session, lateFinish.Send)
	if err != nil || lateResult.Result == nil || lateResult.Result.OK {
		t.Fatalf("viewer received a credential after removal: %v", err)
	}
	if _, err := viewer.ViewerStartOrganization(t.Context(), req); kernel.PublicError(err).Code != string(wire.CodeNotFound) {
		t.Fatal("former member could reconnect", err)
	}
}

func TestOrganizationGrantNativeLoopback(t *testing.T) {
	binary, helper := os.Getenv("QUIETDESK_ORGANIZATION_NATIVE"), os.Getenv("QUIETDESK_ACCOUNT_HELPER")
	if binary == "" || helper == "" {
		t.Skip("run scripts/run-organization-grant-checks.sh for native evidence")
	}
	f := runServer(t)
	orgPasswordAccount(t, f, "org-native-host")
	orgPasswordAccount(t, f, "org-native-viewer")
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
	defer cancel()
	// Join the child before reading its buffered log or shutting down its server.
	cmd := exec.CommandContext(ctx, binary, helper, root, f.url, "org-native-host", "org-native-viewer")
	cmd.Env = append(os.Environ(), "QUIETDESK_ORGANIZATION_NATIVE=1")
	cmd.Stdin = strings.NewReader(password + "\n" + password + "\n")
	log := &logBuffer{}
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait(); close(done) }()
	defer func() { cancel(); <-done }()
	wait := func(name string) []byte {
		t.Helper()
		for {
			if data, err := os.ReadFile(filepath.Join(root, name)); err == nil {
				return data
			} else if !os.IsNotExist(err) {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				t.Fatalf("native fixture exited before %s: %v\n%s", name, err, log.String())
			case <-ctx.Done():
				t.Fatalf("native fixture did not create %s: %s", name, log.String())
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	var devices []struct{ Account, Device string }
	if err := json.Unmarshal(wait("devices.json"), &devices); err != nil || len(devices) != 2 {
		t.Fatalf("bad native fixture metadata: %v", err)
	}
	host := auth.Actor{AccountID: devices[0].Account, DeviceUUID: devices[0].Device}
	viewer := auth.Actor{AccountID: devices[1].Account, DeviceUUID: devices[1].Device}
	req := orgGrantSetup(t, f, host, viewer)
	policy := wire.OrganizationPolicyWrite{OrganizationID: req.OrganizationID, TargetID: req.OrganizationID,
		Scope: "organization", Profile: &wire.OrganizationPermissionProfile{RequireWatermark: true}}
	if _, err := f.service.Organizations.WritePolicy(ctx, host, policy); err != nil {
		t.Fatal(err)
	}
	write := func(name string, data []byte) {
		t.Helper()
		tmp := filepath.Join(root, name+".tmp")
		if err := os.WriteFile(tmp, data, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	write("target.json", data)
	wait("online")
	var id string
	if err := f.db.QueryRow("SELECT id FROM organization_grants WHERE claimed_at IS NOT NULL ORDER BY rowid DESC LIMIT 1").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Organizations.RevokeGrant(t.Context(), host, wire.OrganizationGrantRevoke{
		OrganizationID: req.OrganizationID, ID: id}); err != nil {
		t.Fatal(err)
	}
	write("revoked", []byte(fmt.Sprint(time.Now().UnixMilli())))
	wait("closed-online")
	reportDeadline := time.Now().Add(3 * time.Second)
	for {
		var actionCount int
		if err := f.db.QueryRow(`SELECT count(*) FROM audit
			WHERE organization_id=? AND correlation_id=? AND organization_resource=? AND actor_id=?
				AND action='organization.session.ended' AND outcome='host_reported_closed'`,
			req.OrganizationID, id, req.MachineID, host.DeviceUUID).Scan(&actionCount); err != nil {
			t.Fatal(err)
		}
		if actionCount == 1 {
			break
		}
		if time.Now().After(reportDeadline) {
			t.Fatal("native control closure did not produce a correlated host audit event")
		}
		time.Sleep(20 * time.Millisecond)
	}
	wait("policy-online")
	policy.IfRevision = 1
	policy.Profile.DenyControl = true
	if _, err := f.service.Organizations.WritePolicy(ctx, host, policy); err != nil {
		t.Fatal(err)
	}
	write("policy-updated", []byte(fmt.Sprint(time.Now().UnixMilli())))
	wait("policy-closed")

	// Compress the second lease at issuance to exercise real timers without
	// waiting for the full production maximum.
	if _, err := f.db.Exec(`CREATE TRIGGER fixture_short_organization_grant AFTER INSERT ON organization_grants
		BEGIN UPDATE organization_grants SET expires_at=unixepoch()+8 WHERE id=NEW.id; END`); err != nil {
		t.Fatal(err)
	}
	write("short-lease", nil)
	wait("going-offline")
	f.http.CloseClientConnections()
	f.http.Close()
	write("offline", nil)
	if err := <-done; err != nil {
		t.Fatalf("native fixture: %v\n%s", err, log.String())
	}
	t.Log(log.String())
}
