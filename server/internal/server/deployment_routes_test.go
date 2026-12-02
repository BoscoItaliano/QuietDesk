package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"quietdesk/account/kernel"
	"quietdesk/account/managed"
	"quietdesk/account/wire"
	"quietdesk/server/internal/testclient"
)

func TestDeploymentEnrollmentRetryScopeAndRevocation(t *testing.T) {
	f := newFixture(t, false)
	adminAccount, admin := organizationFixtureAccount(t, f, "deployment-admin", "user")
	outsiderAccount, outsider := organizationFixtureAccount(t, f, "deployment-outsider", "user")
	org := organizationCreate(t, admin, "Deployment")
	otherOrg := organizationCreate(t, outsider, "Other tenant")
	groupRequest := organizationCommand(t, "create-group", org, "")
	groupRequest.Name = "Pilot"
	group := organizationWrite(t, admin, groupRequest)

	bind := func(owner *testclient.Client) (*testclient.Client, int64) {
		t.Helper()
		machine := f.device()
		req := wire.ManagedMachineOwnerRequest{Action: wire.MachineReserve, ID: machine.Device.UUID,
			DeviceUUID: owner.Device.UUID, SignPub: machine.Device.SignPub}
		pending := signed[wire.ManagedMachineStatus](t, owner, http.MethodPost, wire.ManagedMachineOwnerPath, req, http.StatusOK)
		signed[wire.ManagedMachineStatus](t, machine, http.MethodPost, wire.ManagedMachineRuntimePath,
			wire.ManagedMachineRuntimeRequest{Version: pending.Version}, http.StatusOK)
		req = wire.ManagedMachineOwnerRequest{Action: wire.MachineConfirm, ID: machine.Device.UUID, Version: pending.Version}
		signed[wire.ManagedMachineStatus](t, owner, http.MethodPost, wire.ManagedMachineOwnerPath, req, http.StatusOK)
		return machine, pending.Version
	}
	first, version := bind(admin)
	outsiderMachine, _ := bind(outsider)
	newAdminDevice := func() *testclient.Client {
		device := f.device()
		f.logIn(device, adminAccount.Username)
		return device
	}
	second, secondVersion := bind(newAdminDevice())
	third, thirdVersion := bind(newAdminDevice())

	const path = wire.ManagedMachineEnrollmentPath
	issue := func(uses int64) wire.MachineEnrollmentRequest {
		t.Helper()
		req := organizationCommand(t, "issue-deployment-invite", org, adminAccount.ID)
		req.GroupID, req.InviteCode, req.MaxUses, req.LifetimeMinutes = group, organizationToken(t), uses, 1
		return wire.MachineEnrollmentRequest{InviteID: organizationWrite(t, admin, req), OrganizationID: org,
			GroupID: group, MachineID: first.Device.UUID, MachineVersion: version, InstallVersion: "0.7.69.129", Code: req.InviteCode}
	}
	policy := wire.OrganizationPolicyWrite{OrganizationID: org, Scope: "group", TargetID: group,
		Profile: &wire.OrganizationPermissionProfile{DenyControl: true}}
	signed[wire.OrganizationPolicyWritten](t, admin, http.MethodPost, wire.OrganizationPolicyWritePath, policy, http.StatusOK)
	request := issue(2)
	fail(t, admin, http.MethodPost, path, request, wire.CodeBadSignature)
	wrong := request
	wrong.MachineID = outsiderMachine.Device.UUID
	fail(t, outsiderMachine, http.MethodPost, path, wrong, wire.CodeTokenInvalid)
	wrong = request
	wrong.OrganizationID = otherOrg
	fail(t, first, http.MethodPost, path, wrong, wire.CodeTokenInvalid)
	badIssue := organizationCommand(t, "issue-deployment-invite", otherOrg, outsiderAccount.ID)
	badIssue.GroupID, badIssue.InviteCode, badIssue.MaxUses, badIssue.LifetimeMinutes = group, organizationToken(t), 1, 1
	fail(t, outsider, http.MethodPost, wire.OrganizationWritePath, badIssue, wire.CodeNotFound)

	dir, private := t.TempDir(), t.TempDir()
	if err := managed.Write(filepath.Join(dir, managed.DeploymentFile), request); err != nil {
		t.Fatal(err)
	}
	process := func(offline bool) managed.DeploymentResult {
		t.Helper()
		err := managed.ProcessDeployment(dir, private, first.Device.UUID, version, func(req wire.MachineEnrollmentRequest) (wire.MachineEnrollmentReceipt, error) {
			if offline {
				return wire.MachineEnrollmentReceipt{}, kernel.ErrNetwork
			}
			return signed[wire.MachineEnrollmentReceipt](t, first, http.MethodPost, path, req, http.StatusOK), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(private, managed.DeploymentResultFile))
		var result managed.DeploymentResult
		if err != nil || strings.Contains(string(raw), request.Code) || json.Unmarshal(raw, &result) != nil {
			t.Fatal("local result unreadable or contained the invite")
		}
		return result
	}
	if got := process(true); got.State != "pending" || got.Receipt != nil {
		t.Fatal("offline enrollment did not remain pending")
	}
	joined := process(false)
	if joined.State != "enrolled" || joined.Receipt == nil || joined.Receipt.InstallVersion != request.InstallVersion ||
		!joined.Receipt.Policy.DenyControl || len(joined.Receipt.Policy.Sources) != 1 {
		t.Fatalf("unexpected deployment receipt: %+v", joined)
	}
	if repeated := process(true); !reflect.DeepEqual(joined, repeated) {
		t.Fatal("offline re-delivery replaced the confirmed receipt")
	}
	if repeated := signed[wire.MachineEnrollmentReceipt](t, first, http.MethodPost, path, request, http.StatusOK); !reflect.DeepEqual(*joined.Receipt, repeated) {
		t.Fatal("lost response retry did not return the original receipt")
	}

	statuses := make(chan int, 2)
	var wg sync.WaitGroup
	for _, contestant := range []struct {
		machine *testclient.Client
		version int64
	}{{second, secondVersion}, {third, thirdVersion}} {
		wg.Go(func() {
			req := request
			req.MachineID, req.MachineVersion = contestant.machine.Device.UUID, contestant.version
			resp, err := contestant.machine.Do(t.Context(), http.MethodPost, wire.APIPrefix+path, req)
			if err != nil {
				t.Error(err)
				return
			}
			defer resp.Body.Close()
			statuses <- resp.StatusCode
		})
	}
	wg.Wait()
	close(statuses)
	counts := map[int]int{}
	for status := range statuses {
		counts[status]++
	}
	if counts[http.StatusOK] != 1 || counts[wire.CodeTokenInvalid.HTTPStatus()] != 1 {
		t.Fatalf("last invite use was not atomic: %v", counts)
	}
	revoked := issue(1)
	organizationWrite(t, admin, organizationCommand(t, "revoke-deployment-invite", org, revoked.InviteID))
	fail(t, first, http.MethodPost, path, revoked, wire.CodeTokenInvalid)
	expired := issue(1)
	f.now.Add(61)
	fail(t, first, http.MethodPost, path, expired, wire.CodeExpired)

	organizationWrite(t, admin, organizationCommand(t, "release-machine", org, first.Device.UUID))
	fail(t, first, http.MethodPost, path, request, wire.CodeNotFound)
	signed[wire.ManagedMachineStatus](t, admin, http.MethodPost, wire.ManagedMachineOwnerPath,
		wire.ManagedMachineOwnerRequest{Action: wire.MachineRevoke, ID: first.Device.UUID, Version: version}, http.StatusOK)
	fail(t, first, http.MethodPost, path, request, wire.CodeDeviceRevoked)

	f.assertLogSafe(request.Code, revoked.Code, expired.Code)
	var auditCount, leaks int
	if err := f.db.QueryRow(`SELECT COUNT(*),COALESCE(SUM(instr(detail_json,?)>0),0) FROM audit
		WHERE action='organization.enroll-machine'`, request.Code).Scan(&auditCount, &leaks); err != nil || auditCount != 2 || leaks != 0 {
		t.Fatalf("deployment audit counts %d / %d: %v", auditCount, leaks, err)
	}
}
