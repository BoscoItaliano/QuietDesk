package e2e

import (
	"path/filepath"
	"testing"

	"quietdesk/account/kernel"
	"quietdesk/account/managed"
	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/auth"
)

func TestManagedMachineUsesSeparateKernelCredential(t *testing.T) {
	f := runServer(t)
	ctx := t.Context()
	const username = "machine-owner"
	if _, err := f.service.Accounts.CreateAdmin(ctx, accounts.NewAccount{Username: username, Password: password}); err != nil {
		t.Fatal(err)
	}
	login := func() installation {
		t.Helper()
		device := openKernel(t, f.url, "Same workstation")
		if err := device.LoginPassword(kernel.PasswordLogin{Username: username, Password: password}); err != nil {
			t.Fatal(err)
		}
		waitSnapshot(t, device.Kernel, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn })
		return device
	}
	owner, personal := login(), login()
	target := personal.Snapshot().Device.UUID
	machine := openKernel(t, f.url, "Background machine runtime")
	credential, err := kernel.NewMachineIdentity()
	if err != nil {
		t.Fatal(err)
	}
	reserve, err := credential.Reservation(target)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := owner.ManageMachine(ctx, reserve)
	if err != nil || pending.State != wire.MachinePending || !owner.Snapshot().Server.Features.ManagedMachines {
		t.Fatalf("machine reservation = %+v, %v", pending, err)
	}
	confirm := wire.ManagedMachineOwnerRequest{Action: wire.MachineConfirm, ID: pending.ID, Version: pending.Version}
	expectCode := func(err error, code wire.ErrorCode) {
		t.Helper()
		if err == nil || kernel.PublicError(err).Code != string(code) {
			t.Fatalf("expected %s, got %v", code, err)
		}
	}
	_, err = owner.ManageMachine(ctx, confirm)
	expectCode(err, wire.CodeDeviceConflict)
	proof := wire.ManagedMachineRuntimeRequest{Version: pending.Version}
	heartbeat := wire.ManagedMachineRuntimeRequest{Version: pending.Version, Role: wire.MachineHost}
	_, err = machine.ReportMachine(ctx, credential, heartbeat)
	expectCode(err, wire.CodeNotAllowed)
	proved, err := machine.ReportMachine(ctx, credential, proof)
	if err != nil || proved.State != wire.MachineProved || proved.DeviceUUID != "" {
		t.Fatalf("machine proof = %+v, %v", proved, err)
	}
	bound, err := owner.ManageMachine(ctx, confirm)
	if err != nil || bound.State != wire.MachineBound || bound.OnlineRole != "" {
		t.Fatalf("owner confirmation = %+v, %v", bound, err)
	}
	online, err := machine.ReportMachine(ctx, credential, heartbeat)
	if err != nil || online.OnlineRole != wire.MachineHost || online.OnlineUntil <= online.LastSeen {
		t.Fatalf("machine heartbeat = %+v, %v", online, err)
	}
	seen := waitSnapshot(t, owner.Kernel, func(s kernel.Snapshot) bool {
		for _, device := range s.Devices {
			if device.UUID == target && device.ManagedMachine != nil && device.ManagedMachine.OnlineRole == wire.MachineHost {
				return true
			}
		}
		return false
	})
	if len(seen.Devices) != 2 || seen.Devices[0].Name != seen.Devices[1].Name || seen.Devices[0].UUID == seen.Devices[1].UUID {
		t.Fatalf("same-name devices did not stay distinct: %+v", seen.Devices)
	}
	for _, device := range seen.Devices {
		if device.UUID == target && device.ManagedMachine.Reference() != (wire.DeviceReference{Kind: "machine", ID: pending.ID}) {
			t.Fatalf("incorrect machine reference: %+v", device.ManagedMachine)
		}
	}
	unlink := wire.ManagedMachineOwnerRequest{Action: wire.MachineUnlink, ID: pending.ID, Version: pending.Version}
	detached, err := owner.ManageMachine(ctx, unlink)
	if err != nil || detached.State != wire.MachineDetached || detached.Version != pending.Version+1 {
		t.Fatalf("machine unlink = %+v, %v", detached, err)
	}
	retry, err := owner.ManageMachine(ctx, unlink)
	if err != nil || retry != detached {
		t.Fatalf("repeat unlink = %+v, %v", retry, err)
	}
	machine.Close()
	restarted := openKernel(t, f.url, "Restarted machine runtime")
	_, err = restarted.ReportMachine(ctx, credential, heartbeat)
	expectCode(err, wire.CodeDeviceRevoked)
	waitSnapshot(t, owner.Kernel, func(s kernel.Snapshot) bool {
		return len(s.Devices) == 2 && s.Devices[0].ManagedMachine == nil && s.Devices[1].ManagedMachine == nil
	})
}

func TestWindowsMachineRuntimeEnrollmentRevocationAndDisable(t *testing.T) {
	f := runServer(t)
	ctx := t.Context()
	login := func(username string) installation {
		t.Helper()
		if _, err := f.service.Accounts.CreateAdmin(ctx, accounts.NewAccount{Username: username, Password: password}); err != nil {
			t.Fatal(err)
		}
		device := openKernel(t, f.url, "Same Windows workstation")
		if err := device.LoginPassword(kernel.PasswordLogin{Username: username, Password: password}); err != nil {
			t.Fatal(err)
		}
		waitSnapshot(t, device.Kernel, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn })
		return device
	}
	owner, otherUser := login("windows-owner"), login("windows-other")
	dir := t.TempDir()
	// The Windows executable supplies DPAPI. This fixture exercises the same durable
	// runtime with an isolated temporary store and a real signed loopback service.
	copyBytes := func(data []byte) ([]byte, error) { return append([]byte(nil), data...), nil }
	restart := func() *managed.Runtime {
		r := &managed.Runtime{Private: dir, Control: dir, Public: dir, Seal: copyBytes, Open: copyBytes, AllowLoopback: true}
		t.Cleanup(r.Close)
		if err := r.Load(); err != nil {
			t.Fatal(err)
		}
		return r
	}
	read := func(r *managed.Runtime, command *managed.Command) managed.Status {
		t.Helper()
		if command != nil {
			if err := managed.Write(filepath.Join(dir, "command.json"), command); err != nil {
				t.Fatal(err)
			}
		}
		if err := r.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		var status managed.Status
		if err := managed.Read(filepath.Join(dir, "status.json"), &status); err != nil {
			t.Fatal(err)
		}
		return status
	}
	enroll := func(r *managed.Runtime, sequence string) (managed.Status, wire.ManagedMachineStatus) {
		t.Helper()
		status := read(r, &managed.Command{ID: sequence + "-provision", Action: "provision", Server: f.url, Device: owner.Snapshot().Device.UUID})
		if status.Reservation == nil || status.Disabled || status.Error != nil || status.Server != f.url {
			t.Fatalf("runtime provision = %+v", status)
		}
		pending, err := owner.ManageMachine(ctx, *status.Reservation)
		if err != nil || pending.State != wire.MachinePending {
			t.Fatalf("reserve = %+v, %v", pending, err)
		}
		confirm := wire.ManagedMachineOwnerRequest{Action: wire.MachineConfirm, ID: pending.ID, Version: pending.Version}
		if _, err := owner.ManageMachine(ctx, confirm); kernel.PublicError(err).Code != string(wire.CodeDeviceConflict) {
			t.Fatalf("owner confirmed without proof: %v", err)
		}
		out := read(r, &managed.Command{ID: sequence + "-proof", Action: "prove", Machine: pending.ID, Version: pending.Version})
		if out.Machine == nil || out.Machine.State != wire.MachineProved || out.Machine.OnlineRole != "" {
			t.Fatalf("proof appeared online: %+v", out)
		}
		if _, err := otherUser.ManageMachine(ctx, confirm); err == nil {
			t.Fatal("another user's confirmation succeeded")
		}
		if _, err := owner.ManageMachine(ctx, confirm); err != nil {
			t.Fatal(err)
		}
		return status, pending
	}
	r := restart()
	first, pending := enroll(r, "first")
	r.Close()
	r = restart()
	out := read(r, nil)
	if out.Machine == nil || out.Machine.OnlineRole != wire.MachineAgent {
		t.Fatalf("restart did not resume the agent-only heartbeat: %+v", out)
	}
	account := owner.Snapshot().Account
	actor := auth.Actor{AccountID: account.ID, DeviceUUID: owner.Snapshot().Device.UUID}
	write := func(req wire.OrganizationWriteRequest) string {
		t.Helper()
		mutation, err := auth.NewUUID()
		if err != nil {
			t.Fatal(err)
		}
		req.MutationID = mutation
		reply, err := f.service.Organizations.Write(ctx, actor, req)
		if err != nil {
			t.Fatal(err)
		}
		return reply.ID
	}
	org := write(wire.OrganizationWriteRequest{Action: "create", Name: "Windows pilot"})
	group := write(wire.OrganizationWriteRequest{Action: "create-group", OrganizationID: org, Name: "QA"})
	code, err := wire.GenerateEnrollmentToken()
	if err != nil {
		t.Fatal(err)
	}
	invite := write(wire.OrganizationWriteRequest{Action: "issue-deployment-invite", OrganizationID: org, GroupID: group,
		TargetID: account.ID, InviteCode: code, MaxUses: 1, LifetimeMinutes: 30})
	deployment := wire.MachineEnrollmentRequest{InviteID: invite, OrganizationID: org, GroupID: group,
		MachineID: pending.ID, MachineVersion: pending.Version, InstallVersion: "0.7.69.129", Code: code}
	if err := managed.Write(filepath.Join(dir, managed.DeploymentFile), deployment); err != nil {
		t.Fatal(err)
	}
	r.Close()
	r = restart()
	read(r, nil)
	var result managed.DeploymentResult
	if err := managed.Read(filepath.Join(dir, managed.DeploymentResultFile), &result); err != nil ||
		result.Receipt == nil || result.Receipt.MachineID != pending.ID || result.Receipt.GroupID != group {
		t.Fatalf("Windows worker deployment result: %+v (%v)", result, err)
	}
	inspect := wire.ManagedMachineOwnerRequest{Action: wire.MachineInspect, ID: pending.ID}
	if _, err := otherUser.ManageMachine(ctx, inspect); err == nil {
		t.Fatal("another user could inspect the owner binding")
	}
	revoke := wire.ManagedMachineOwnerRequest{Action: wire.MachineRevoke, ID: pending.ID, Version: pending.Version}
	if _, err := owner.ManageMachine(ctx, revoke); err != nil {
		t.Fatal(err)
	}
	r.Close()
	r = restart()
	out = read(r, nil)
	if !out.Retired || out.Machine != nil || out.ReportError == nil || out.ReportError.Code != string(wire.CodeDeviceRevoked) {
		t.Fatalf("revoked key rejoined after restart: %+v", out)
	}
	r.Close()
	r = restart()
	if out := read(r, nil); !out.Retired || out.Machine != nil {
		t.Fatalf("terminal state was not durable: %+v", out)
	}
	out = read(r, &managed.Command{ID: "disable-revoked", Action: "disable"})
	if !out.Disabled || out.Reservation != nil || out.Error != nil {
		t.Fatalf("disable retained retired credential: %+v", out)
	}
	second, binding := enroll(r, "second")
	if first.Reservation.ID == second.Reservation.ID || first.Reservation.SignPub == second.Reservation.SignPub {
		t.Fatal("new enrollment reused the revoked identity")
	}
	if out = read(r, nil); out.Machine == nil || out.Machine.OnlineRole != wire.MachineAgent {
		t.Fatalf("second machine never came online: %+v", out)
	}
	out = read(r, &managed.Command{ID: "disable-bound", Action: "disable"})
	if !out.Disabled || out.Reservation != nil || out.Error != nil {
		t.Fatalf("disable failed: %+v", out)
	}
	inspect.ID = binding.ID
	bound, err := owner.ManageMachine(ctx, inspect)
	if err != nil || bound.State != wire.MachineBound || bound.OnlineRole != "" {
		t.Fatalf("disable changed the owner binding or left the lease active: %+v, %v", bound, err)
	}
	if owner.Snapshot().Device.UUID != second.Reservation.DeviceUUID {
		t.Fatal("machine disable changed the existing personal device identity")
	}
}
