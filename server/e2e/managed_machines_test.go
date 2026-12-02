package e2e

import (
	"testing"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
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
