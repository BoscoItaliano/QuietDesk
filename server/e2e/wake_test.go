package e2e

import (
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/auth"
)

func TestWakeKernelCompletesOnlyAfterTargetHeartbeat(t *testing.T) {
	f := runServer(t)
	ctx := t.Context()
	const username = "wake-kernel-owner"
	if _, err := f.service.Accounts.CreateAdmin(ctx, accounts.NewAccount{Username: username, Password: password}); err != nil {
		t.Fatal(err)
	}
	login := func() installation {
		t.Helper()
		k := openKernel(t, f.url, "Synthetic wake client")
		if err := k.LoginPassword(kernel.PasswordLogin{Username: username, Password: password}); err != nil {
			t.Fatal(err)
		}
		waitSnapshotWithin(t, k.Kernel, 20*time.Second, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn })
		return k
	}
	owner := login()
	if !owner.Snapshot().Server.Features.WakeRelay {
		t.Fatal("server discovery omitted wake relay support")
	}
	background := openKernel(t, f.url, "Synthetic wake runtime")
	enroll := func(device installation) kernel.MachineIdentity {
		t.Helper()
		id, err := kernel.NewMachineIdentity()
		if err != nil {
			t.Fatal(err)
		}
		reserve, err := id.Reservation(device.Snapshot().Device.UUID)
		if err != nil {
			t.Fatal(err)
		}
		r, err := owner.ManageMachine(ctx, reserve)
		if err != nil || r.State != wire.MachinePending {
			t.Fatalf("reserve = %+v, %v", r, err)
		}
		if _, err := background.ReportMachine(ctx, id, wire.ManagedMachineRuntimeRequest{Version: r.Version}); err != nil {
			t.Fatal(err)
		}
		if _, err := owner.ManageMachine(ctx, wire.ManagedMachineOwnerRequest{Action: wire.MachineConfirm, ID: r.ID, Version: r.Version}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	target, relay := enroll(owner), enroll(login())
	site, err := auth.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	wake := func(req wire.WakeOwnerRequest) wire.WakeOwnerReply {
		t.Helper()
		r, err := owner.WakeOwner(ctx, req)
		if err != nil || r.Reason != "" {
			t.Fatalf("wake %s = %+v, %v", req.Action, r, err)
		}
		return r
	}
	for _, id := range []string{target.UUID, relay.UUID} {
		wake(wire.WakeOwnerRequest{Action: wire.WakeConfigureSite, Machine: id, Site: site})
	}
	wake(wire.WakeOwnerRequest{Action: wire.WakeRegister, Machine: target.UUID, Site: site,
		Proxy: relay.UUID, MAC: "02:aa:bb:cc:dd:ee"})
	key, err := auth.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	job := wake(wire.WakeOwnerRequest{Action: wire.WakeCreate, Machine: target.UUID, Key: key}).Job
	runtime := wire.WakeRuntimeRequest{Version: 1, Site: site}
	if result, err := background.WakeMachine(ctx, relay, runtime); err != nil || result.Job == nil || result.Job.ID != job.ID {
		t.Fatalf("relay claim = %+v, %v", result, err)
	}
	runtime.ID = job.ID
	if result, err := background.WakeMachine(ctx, relay, runtime); err != nil || result.Job.State != wire.WakeSent {
		t.Fatalf("relay synthetic egress receipt = %+v, %v", result, err)
	}
	hb := wire.ManagedMachineRuntimeRequest{Version: 1, Role: wire.MachineAgent}
	inspect := wire.WakeOwnerRequest{Action: wire.WakeInspect, ID: job.ID}
	if _, err := background.ReportMachine(ctx, relay, hb); err != nil {
		t.Fatal(err)
	}
	if got := wake(inspect).Job; got.State != wire.WakeSent {
		t.Fatalf("relay heartbeat resolved target: %+v", got)
	}
	if _, err := background.ReportMachine(ctx, target, hb); err != nil {
		t.Fatal(err)
	}
	if got := wake(inspect).Job; got.State != wire.WakeOnline || got.OnlineAt < got.SentAt {
		t.Fatalf("target's ordinary kernel heartbeat did not confirm wake: %+v", got)
	}
}
