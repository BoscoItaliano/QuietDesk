package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/devices"
	"quietdesk/server/internal/testclient"
)

func TestManagedBackupSignedTenantAuthorization(t *testing.T) {
	path := filepath.Join(t.TempDir(), "backup.json")
	f := newFixtureWithOptions(t, true, func(_ *fixture, options *Options) { options.BackupPolicyFile = path })
	_, owner := organizationFixtureAccount(t, f, "backup-owner", "user")
	_, other := organizationFixtureAccount(t, f, "backup-outsider", "user")
	org := organizationCreate(t, owner, "Backup tenant")
	otherOrg := organizationCreate(t, other, "Other tenant")
	machine, outsider := f.device(), f.device()
	version := bindBackupMachine(t, owner, machine, org)
	otherVersion := bindBackupMachine(t, other, outsider, otherOrg)
	req := wire.ManagedBackupRequest{Version: version, Target: "10000000-0000-4000-8000-000000000001",
		Operation: "10000000-0000-4000-8000-000000000002", Snapshot: "10000000-0000-4000-8000-000000000003",
		Action: "restore", Stage: "start"}
	policy := devices.BackupPolicy{Organization: org, Machine: machine.Device.UUID, Target: req.Target, Until: f.now.Load() + 120, Retention: 60}
	configure := func(policies ...devices.BackupPolicy) {
		t.Helper()
		raw, err := json.Marshal(policies)
		if err != nil {
			t.Fatal(err)
		}
		staging := path + ".new"
		if err := os.WriteFile(staging, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(staging, path); err != nil {
			t.Fatal(err)
		}
	}
	errorCode := func(client *testclient.Client, request wire.ManagedBackupRequest, code wire.ErrorCode) {
		t.Helper()
		fail(t, client, http.MethodPost, wire.ManagedBackupPath, request, code)
	}
	errorCode(machine, req, wire.CodeUnavailable)
	configure(policy)
	grant := signed[wire.ManagedBackupGrant](t, machine, http.MethodPost, wire.ManagedBackupPath, req, http.StatusOK)
	if grant.Organization != org || grant.ExpiresAt != f.now.Load()+60 {
		t.Fatalf("invalid grant: %+v", grant)
	}
	crossTenant := req
	crossTenant.Version = otherVersion
	errorCode(outsider, crossTenant, wire.CodeNotAllowed)
	req.Stage, req.ExpiresAt = "publish", grant.ExpiresAt
	f.now.Add(60)
	errorCode(machine, req, wire.CodeExpired)
	req.ExpiresAt += 60
	configure()
	errorCode(machine, req, wire.CodeNotAllowed)
	configure(policy)
	signed[wire.ManagedBackupGrant](t, machine, http.MethodPost, wire.ManagedBackupPath, req, http.StatusOK)
	req.Stage = "succeeded"
	signed[wire.ManagedBackupGrant](t, machine, http.MethodPost, wire.ManagedBackupPath, req, http.StatusOK)
	f.now.Add(60)
	errorCode(machine, req, wire.CodeExpired)
	policy.Until += 60
	configure(policy)
	signed[wire.ManagedMachineStatus](t, owner, http.MethodPost, wire.ManagedMachineOwnerPath,
		wire.ManagedMachineOwnerRequest{ID: machine.Device.UUID, Version: version, Action: wire.MachineRevoke}, http.StatusOK)
	errorCode(machine, req, wire.CodeDeviceRevoked)
	var total, successes int
	err := f.db.QueryRowContext(t.Context(), `SELECT COUNT(*), COUNT(CASE WHEN outcome='succeeded' THEN 1 END)
		FROM audit WHERE organization_id=? AND actor_id=? AND correlation_id=? AND target=?`,
		org, machine.Device.UUID, req.Operation, req.Target).Scan(&total, &successes)
	if err != nil || total != 3 || successes != 1 {
		t.Fatalf("unexpected audit trail: %d entries, %d successes: %v", total, successes, err)
	}
}

func bindBackupMachine(t *testing.T, owner, machine *testclient.Client, org string) int64 {
	t.Helper()
	id := machine.Device.UUID
	reservation := wire.ManagedMachineOwnerRequest{Action: wire.MachineReserve, ID: id,
		DeviceUUID: owner.Device.UUID, SignPub: machine.Device.SignPub}
	pending := signed[wire.ManagedMachineStatus](t, owner, http.MethodPost, wire.ManagedMachineOwnerPath, reservation, http.StatusOK)
	signed[wire.ManagedMachineStatus](t, machine, http.MethodPost, wire.ManagedMachineRuntimePath,
		wire.ManagedMachineRuntimeRequest{Version: pending.Version}, http.StatusOK)
	bound := signed[wire.ManagedMachineStatus](t, owner, http.MethodPost, wire.ManagedMachineOwnerPath,
		wire.ManagedMachineOwnerRequest{ID: id, Version: pending.Version, Action: wire.MachineConfirm}, http.StatusOK)
	organizationWrite(t, owner, organizationCommand(t, "assign-machine", org, id))
	return bound.Version
}
