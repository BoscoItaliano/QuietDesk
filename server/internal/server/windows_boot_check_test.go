package server

import (
	"net/http"
	"strings"
	"testing"

	"quietdesk/account/wire"
)

func TestWindowsBootCheckBoundToRequesterMachineAndLease(t *testing.T) {
	f := newFixture(t, false)
	owner, other := f.create("probe-owner"), f.create("probe-other")
	viewer, second, outsider, target, agent := f.device(), f.device(), f.device(), f.device(), f.device()
	target.Device.Platform = "windows"
	f.logIn(target, owner.Username)
	f.logIn(viewer, owner.Username)
	f.logIn(second, owner.Username)
	f.logIn(outsider, other.Username)
	const ownerPath, runtimePath = wire.ManagedMachineOwnerPath, wire.ManagedMachineRuntimePath
	manage := func(r wire.ManagedMachineOwnerRequest) wire.ManagedMachineStatus {
		t.Helper()
		return signed[wire.ManagedMachineStatus](t, viewer, http.MethodPost, ownerPath, r, http.StatusOK)
	}
	report := func(r wire.ManagedMachineRuntimeRequest) wire.ManagedMachineStatus {
		t.Helper()
		return signed[wire.ManagedMachineStatus](t, agent, http.MethodPost, runtimePath, r, http.StatusOK)
	}
	proposal := manage(wire.ManagedMachineOwnerRequest{Action: wire.MachineReserve, ID: agent.Device.UUID,
		DeviceUUID: target.Device.UUID, SignPub: agent.Device.SignPub})
	report(wire.ManagedMachineRuntimeRequest{Version: proposal.Version})
	check := wire.ManagedMachineOwnerRequest{Action: wire.MachineCheckBoot, ID: proposal.ID, DeviceUUID: target.Device.UUID, Version: proposal.Version, CheckID: f.device().Device.UUID}
	fail(t, viewer, http.MethodPost, ownerPath, check, wire.CodeDeviceConflict)
	manage(wire.ManagedMachineOwnerRequest{Action: wire.MachineConfirm, ID: proposal.ID, Version: proposal.Version})
	fail(t, viewer, http.MethodPost, ownerPath, check, wire.CodeDeviceConflict)
	heartbeat := wire.ManagedMachineRuntimeRequest{Version: proposal.Version, Role: wire.MachineAgent}
	report(heartbeat)
	fail(t, outsider, http.MethodPost, ownerPath, check, wire.CodeNotFound)
	fail(t, target, http.MethodPost, ownerPath, check, wire.CodeDeviceConflict)
	wrong := check
	wrong.Version++
	fail(t, viewer, http.MethodPost, ownerPath, wrong, wire.CodeDeviceConflict)
	wrong = check
	wrong.DeviceUUID = second.Device.UUID
	fail(t, viewer, http.MethodPost, ownerPath, wrong, wire.CodeDeviceConflict)
	wrong = check
	wrong.CheckID = "other"
	fail(t, viewer, http.MethodPost, ownerPath, wrong, wire.CodeBadRequest)
	start := manage(check)
	if start.BootCheck == nil || start.BootCheck.ID != check.CheckID || start.BootCheck.RespondedAt != 0 || start.BootChallenge != "" || start.BootCheck.ExpiresAt != f.now.Load()+45 {
		t.Fatalf("incorrect start: %+v", start)
	}
	f.now.Add(2)
	if retry := manage(check); retry.BootCheck == nil || *retry.BootCheck != *start.BootCheck {
		t.Fatal("retry changed check")
	}
	fail(t, second, http.MethodPost, ownerPath, check, wire.CodeDeviceConflict)
	read := check
	read.Action = wire.MachineReadBootCheck
	fail(t, second, http.MethodPost, ownerPath, read, wire.CodeExpired)
	challenge := report(heartbeat).BootChallenge
	if !wire.ValidServerID(challenge) || challenge == check.CheckID {
		t.Fatal("missing server challenge")
	}
	proof := heartbeat
	proof.BootProof = "bad"
	fail(t, agent, http.MethodPost, runtimePath, proof, wire.CodeBadRequest)
	proof.BootProof = strings.Repeat("1", 32)
	if report(proof).BootChallenge != challenge || manage(read).BootCheck.RespondedAt != 0 {
		t.Fatal("accepted mismatched answer")
	}
	proof.BootProof = challenge
	fail(t, target, http.MethodPost, runtimePath, proof, wire.CodeBadSignature)
	if report(proof).BootChallenge != "" {
		t.Fatal("nonce was not consumed")
	}
	ack := manage(read)
	if ack.BootCheck.RespondedAt != f.now.Load() || ack.BootChallenge != "" || ack.OnlineRole != wire.MachineAgent {
		t.Fatal("proof misclassified")
	}
	f.now.Add(1)
	report(proof)
	if *manage(read).BootCheck != *ack.BootCheck {
		t.Fatal("duplicate changed receipt")
	}
	f.now.Add(42)
	fail(t, viewer, http.MethodPost, ownerPath, read, wire.CodeExpired)
	if err := f.service.Devices.SweepManagedMachines(t.Context()); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := f.db.QueryRow("SELECT count(*) FROM windows_boot_checks").Scan(&count); err != nil || count != 0 {
		t.Fatalf("expired checks %d %v", count, err)
	}
	manage(check)
	if got := report(proof); got.BootChallenge == "" || got.BootChallenge == challenge || manage(read).BootCheck.RespondedAt != 0 {
		t.Fatal("old proof applied to fresh request")
	}
	report(wire.ManagedMachineRuntimeRequest{Version: proposal.Version, Role: wire.MachineOffline})
	report(heartbeat)
	fail(t, viewer, http.MethodPost, ownerPath, read, wire.CodeExpired)
	manage(check)
	manage(wire.ManagedMachineOwnerRequest{Action: wire.MachineRevoke, ID: proposal.ID, Version: proposal.Version})
	fail(t, agent, http.MethodPost, runtimePath, proof, wire.CodeDeviceRevoked)
	fail(t, viewer, http.MethodPost, ownerPath, read, wire.CodeDeviceConflict)
	if err := f.db.QueryRow("SELECT count(*) FROM windows_boot_checks").Scan(&count); err != nil || count != 0 {
		t.Fatalf("revoked checks %d %v", count, err)
	}
}
