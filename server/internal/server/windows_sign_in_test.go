package server

import (
	"net/http"
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/testclient"
)

func TestWindowsSignInAgentAndOwner(t *testing.T) {
	f := newFixture(t, false)
	_, owner := organizationFixtureAccount(t, f, "win-owner", "user")
	_, outsider := organizationFixtureAccount(t, f, "win-other", "user")
	target, agent := f.device(), f.device()
	target.Device.Platform = "windows"
	f.logIn(target, "win-owner")
	const manage, runtime = wire.ManagedMachineOwnerPath, wire.ManagedMachineRuntimePath
	pending := signed[wire.ManagedMachineStatus](t, owner, http.MethodPost, manage, wire.ManagedMachineOwnerRequest{
		Action: wire.MachineReserve, ID: agent.Device.UUID, DeviceUUID: target.Device.UUID, SignPub: agent.Device.SignPub,
	}, http.StatusOK)
	request := wire.ManagedMachineOwnerRequest{Action: wire.MachineWindowsSignIn, ID: pending.ID, DeviceUUID: target.Device.UUID, Version: pending.Version}
	heartbeat := func(role wire.ManagedMachineRole, address string) wire.ManagedMachineStatus {
		t.Helper()
		return signed[wire.ManagedMachineStatus](t, agent, http.MethodPost, runtime,
			wire.ManagedMachineRuntimeRequest{Version: pending.Version, Role: role, WindowsSignInAddress: address}, http.StatusOK)
	}
	if heartbeat("", "").CanPublishWindowsSignIn {
		t.Fatal("pending machine eligible for sign-in")
	}
	signed[wire.ManagedMachineStatus](t, owner, http.MethodPost, manage, wire.ManagedMachineOwnerRequest{
		Action: wire.MachineConfirm, ID: pending.ID, Version: pending.Version,
	}, http.StatusOK)
	present := func(want bool) {
		t.Helper()
		directory := signed[wire.DirectoryResponse](t, owner, http.MethodGet, "/devices", nil, http.StatusOK)
		for _, peer := range directory.Devices {
			if peer.UUID == target.Device.UUID && peer.ManagedMachine != nil {
				if peer.ManagedMachine.WindowsSignIn != want || peer.Online || peer.Sharing != nil {
					t.Fatalf("agent and desktop status mixed up: %+v / %+v", peer.ManagedMachine, peer)
				}
				return
			}
		}
		t.Fatal("bound machine missing")
	}
	if s := heartbeat(wire.MachineAgent, ""); !s.CanPublishWindowsSignIn || s.WindowsSignIn {
		t.Fatalf("unexpected initial heartbeat %+v", s)
	}
	present(false)
	const address = "192.168.5.8:3391"
	fail(t, agent, http.MethodPost, runtime, wire.ManagedMachineRuntimeRequest{Version: pending.Version, Role: wire.MachineAgent, WindowsSignInAddress: "127.0.0.1:3389"}, wire.CodeBadRequest)
	fail(t, agent, http.MethodPost, runtime, wire.ManagedMachineRuntimeRequest{Version: pending.Version, Role: wire.MachineHost, WindowsSignInAddress: address}, wire.CodeBadRequest)
	if s := heartbeat(wire.MachineAgent, address); !s.WindowsSignIn || s.WindowsSignInAddress != "" {
		t.Fatalf("agent response %+v", s)
	}
	present(true)
	lookup := func(actor *testclient.Client, want string) {
		t.Helper()
		r := signed[wire.ManagedMachineStatus](t, actor, http.MethodPost, manage, request, http.StatusOK)
		if r.WindowsSignInAddress != want || !r.WindowsSignIn || r.OnlineRole != wire.MachineAgent || r.DeviceUUID != target.Device.UUID {
			t.Fatalf("bad sign-in reply %+v", r)
		}
	}
	lookup(owner, address)
	inspection := signed[wire.ManagedMachineStatus](t, owner, http.MethodPost, manage,
		wire.ManagedMachineOwnerRequest{ID: pending.ID, Action: wire.MachineInspect}, http.StatusOK)
	if inspection.WindowsSignInAddress != "" {
		t.Fatal("ordinary inspection returned an address")
	}
	fail(t, outsider, http.MethodPost, manage, request, wire.CodeNotFound)
	fail(t, target, http.MethodPost, manage, request, wire.CodeBadRequest)
	wrong := request
	wrong.Version++
	fail(t, owner, http.MethodPost, manage, wrong, wire.CodeNotAllowed)
	wrong = request
	wrong.DeviceUUID = outsider.Device.UUID
	fail(t, owner, http.MethodPost, manage, wrong, wire.CodeNotAllowed)
	heartbeat(wire.MachineAgent, "")
	present(false)
	fail(t, owner, http.MethodPost, manage, request, wire.CodeNotAllowed)
	heartbeat(wire.MachineAgent, address)
	heartbeat(wire.MachineOffline, "")
	present(false)
	heartbeat(wire.MachineAgent, address)
	f.now.Add(90)
	present(false)
	fail(t, owner, http.MethodPost, manage, request, wire.CodeNotAllowed)
	if err := f.service.Devices.SweepManagedMachines(t.Context()); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := f.db.QueryRow("SELECT windows_sign_in FROM managed_machines WHERE id=?", pending.ID).Scan(&stored); err != nil || stored != "" {
		t.Fatalf("stale address retained after expiry: %v", err)
	}
	heartbeat(wire.MachineAgent, address)
	org := organizationCreate(t, owner, "Synthetic customer")
	organizationWrite(t, owner, organizationCommand(t, "assign-machine", org, pending.ID))
	present(false)
	if s := heartbeat(wire.MachineAgent, address); s.CanPublishWindowsSignIn || s.WindowsSignIn || s.OnlineRole != wire.MachineAgent {
		t.Fatalf("unexpected organization status %+v", s)
	}
	fail(t, owner, http.MethodPost, manage, request, wire.CodeNotAllowed)
}
