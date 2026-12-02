package server

import (
	"net/http"
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/testclient"
)

func TestManagedMachineOwnershipAndCredentialSeparation(t *testing.T) {
	f := newFixture(t, false)
	original := f.create("machine-original")
	replacement := f.create("machine-new-user")
	owner, target, outsider := f.device(), f.device(), f.device()
	f.logIn(owner, original.Username)
	f.logIn(target, original.Username)
	f.logIn(outsider, replacement.Username)

	const ownerPath, runtimePath = wire.ManagedMachineOwnerPath, wire.ManagedMachineRuntimePath
	manage := func(req wire.ManagedMachineOwnerRequest) wire.ManagedMachineStatus {
		t.Helper()
		return signed[wire.ManagedMachineStatus](t, owner, http.MethodPost, ownerPath, req, http.StatusOK)
	}
	propose := func(machine *testclient.Client) wire.ManagedMachineOwnerRequest {
		t.Helper()
		req := wire.ManagedMachineOwnerRequest{Action: wire.MachineReserve, ID: machine.Device.UUID,
			DeviceUUID: target.Device.UUID, SignPub: machine.Device.SignPub}
		pending := manage(req)
		if retry := manage(req); retry != pending {
			t.Fatalf("reserve retry returned %+v, initial %+v", retry, pending)
		}
		proved := signed[wire.ManagedMachineStatus](t, machine, http.MethodPost, runtimePath,
			wire.ManagedMachineRuntimeRequest{Version: pending.Version}, http.StatusOK)
		if proved.State != wire.MachineProved {
			t.Fatalf("proof returned %+v", proved)
		}
		return wire.ManagedMachineOwnerRequest{Action: wire.MachineConfirm, ID: req.ID, Version: pending.Version}
	}

	first, other := f.device(), f.device()
	approval := propose(first)
	fail(t, first, http.MethodPost, ownerPath, approval, wire.CodeDeviceRevoked)
	fail(t, outsider, http.MethodPost, ownerPath, approval, wire.CodeNotFound)
	fail(t, target, http.MethodPost, runtimePath, wire.ManagedMachineRuntimeRequest{Version: approval.Version}, wire.CodeBadSignature)
	fail(t, first, http.MethodPost, "/auth/login", wire.LoginRequest{Username: original.Username,
		Password: syntheticPass, Device: first.Device}, wire.CodeDeviceConflict)
	bound := manage(approval)
	second := propose(other)
	fail(t, owner, http.MethodPost, ownerPath, second, wire.CodeDeviceConflict)

	heartbeat := wire.ManagedMachineRuntimeRequest{Version: bound.Version, Role: wire.MachineAgent}
	cursor := currentCursor(t, owner)
	online := signed[wire.ManagedMachineStatus](t, first, http.MethodPost, runtimePath, heartbeat, http.StatusOK)
	f.now.Add(30)
	renewed := signed[wire.ManagedMachineStatus](t, first, http.MethodPost, runtimePath, heartbeat, http.StatusOK)
	if renewed.OnlineRole != wire.MachineAgent || renewed.OnlineUntil-online.OnlineUntil != 30 {
		t.Fatalf("heartbeat did not renew current role: %+v, initially %+v", renewed, online)
	}
	events := signed[wire.EventsResponse](t, owner, http.MethodGet, eventPath(cursor, 0), nil, http.StatusOK)
	if len(events.Events) != 2 || events.Events[1].Type != wire.EventDirectoryChanged {
		t.Fatalf("heartbeat renewal was not published: %+v", events)
	}
	f.now.Add(91)
	if err := f.service.Devices.SweepManagedMachines(t.Context()); err != nil {
		t.Fatal(err)
	}
	expired := manage(wire.ManagedMachineOwnerRequest{Action: wire.MachineInspect, ID: bound.ID})
	if expired.OnlineRole != "" || expired.LastRole != wire.MachineAgent || expired.LastSeen != renewed.LastSeen {
		t.Fatalf("expired role was reported incorrectly: %+v", expired)
	}

	// The same application credential can sign in as another user. The machine
	// association and the competing pending proposal must both be invalidated.
	f.logIn(target, replacement.Username)
	fail(t, first, http.MethodPost, runtimePath, heartbeat, wire.CodeDeviceRevoked)
	fail(t, other, http.MethodPost, runtimePath, wire.ManagedMachineRuntimeRequest{Version: second.Version}, wire.CodeDeviceRevoked)
	fail(t, outsider, http.MethodPost, ownerPath, wire.ManagedMachineOwnerRequest{Action: wire.MachineInspect, ID: bound.ID},
		wire.CodeNotFound)
	f.logIn(target, original.Username)
	fail(t, first, http.MethodPost, runtimePath, heartbeat, wire.CodeDeviceRevoked)
	if state := manage(wire.ManagedMachineOwnerRequest{Action: wire.MachineInspect, ID: bound.ID}); state.State != wire.MachineDetached ||
		state.DeviceUUID != "" || state.Version != bound.Version+1 {
		t.Fatalf("account switch retained the machine binding: %+v", state)
	}

	reinstalled := f.device()
	rebound := manage(propose(reinstalled))
	if rebound.ID == bound.ID || rebound.State != wire.MachineBound {
		t.Fatalf("reinstall took over a previous machine identity: %+v", rebound)
	}
	revoke := wire.ManagedMachineOwnerRequest{Action: wire.MachineRevoke, ID: rebound.ID, Version: rebound.Version}
	revoked := manage(revoke)
	if retry := manage(revoke); revoked.State != wire.MachineRevoked || retry != revoked {
		t.Fatalf("revocation retry changed the result: %+v, initially %+v", retry, revoked)
	}
	fail(t, reinstalled, http.MethodPost, runtimePath,
		wire.ManagedMachineRuntimeRequest{Version: revoked.Version, Role: wire.MachineHost}, wire.CodeDeviceRevoked)

	abandoned := f.device()
	stale := propose(abandoned)
	f.now.Add(301)
	fail(t, owner, http.MethodPost, ownerPath, stale, wire.CodeExpired)
	fresh := manage(propose(f.device()))
	if fresh.State != wire.MachineBound {
		t.Fatalf("expired proposal blocked replacement: %+v", fresh)
	}
	fail(t, abandoned, http.MethodPost, runtimePath, wire.ManagedMachineRuntimeRequest{Version: stale.Version}, wire.CodeDeviceRevoked)

	if err := f.service.Accounts.Delete(t.Context(), original.ID, ""); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := f.db.QueryRow(`SELECT count(*) FROM managed_machines WHERE account_id=?`, original.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("account deletion left %d machine registrations: %v", count, err)
	}
}
