package e2e

import (
	"net/netip"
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
	const username, outsiderName = "wake-kernel-owner", "wake-kernel-outsider"
	for _, name := range []string{username, outsiderName} {
		if _, err := f.service.Accounts.CreateAdmin(ctx, accounts.NewAccount{Username: name, Password: password}); err != nil {
			t.Fatal(err)
		}
	}
	login := func(name string) installation {
		t.Helper()
		k := openKernel(t, f.url, "Synthetic wake client")
		if err := k.LoginPassword(kernel.PasswordLogin{Username: name, Password: password}); err != nil {
			t.Fatal(err)
		}
		waitSnapshotWithin(t, k.Kernel, 20*time.Second, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn })
		return k
	}
	owner, outsider := login(username), login(outsiderName)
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
	home := login(username)
	target, relay := enroll(home), enroll(login(username))
	homeDevice := home.Snapshot().Device.UUID
	ownerDevice := owner.Snapshot().Device.UUID
	if _, err := owner.Routes(homeDevice); err == nil {
		t.Fatal("target without sharing unexpectedly yielded a connection route")
	}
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
	key, err := auth.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	create := wire.WakeOwnerRequest{Action: wire.WakeCreate, Machine: target.UUID, Key: key}
	if reply, err := owner.WakeOwner(ctx, create); err != nil || reply.Job != nil || reply.Reason != wire.WakeNotRegistered {
		t.Fatalf("wake without registration = %+v, %v", reply, err)
	}
	for _, id := range []string{target.UUID, relay.UUID} {
		wake(wire.WakeOwnerRequest{Action: wire.WakeConfigureSite, Machine: id, Site: site})
	}
	wake(wire.WakeOwnerRequest{Action: wire.WakeRegister, Machine: target.UUID, Site: site,
		Proxy: relay.UUID, MAC: "02:aa:bb:cc:dd:ee"})
	if _, err := outsider.WakeOwner(ctx, create); err == nil || kernel.PublicError(err).Code != kernel.ErrNotFound.Code {
		t.Fatalf("other account could request wake: %v", err)
	}
	job := wake(create).Job
	if job == nil || job.State != wire.WakePending {
		t.Fatalf("registered wake did not enter the queue: %+v", job)
	}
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
	if _, err := outsider.WakeOwner(ctx, inspect); err == nil || kernel.PublicError(err).Code != kernel.ErrNotFound.Code {
		t.Fatalf("other account could inspect wake: %v", err)
	}
	if got := wake(create).Job; got == nil || got.ID != job.ID || got.State != wire.WakeSent {
		t.Fatalf("retry after simulated lost reply did not recover original job: %+v", got)
	}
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
	prefixes := []netip.Prefix{netip.MustParsePrefix("192.168.92.0/24")}
	share := func(device installation, address string) {
		t.Helper()
		if err := device.SetHost(kernel.HostStatus{Sharing: true, Port: 5908, LAN: []string{address}, LANPrefixes: prefixes}); err != nil {
			t.Fatal(err)
		}
	}
	route := func(viewer installation, deviceID string) {
		t.Helper()
		waitSnapshotWithin(t, viewer.Kernel, 20*time.Second, func(s kernel.Snapshot) bool {
			return peerPresent(s.Devices, deviceID, "", "connectable")
		})
		plan, err := viewer.Routes(deviceID)
		if err != nil || plan.Mode != "account" || plan.Target.UUID != deviceID || len(plan.Routes) == 0 {
			t.Fatalf("ordinary account connection did not route to its target: %v", err)
		}
	}
	if err := owner.SetHost(kernel.HostStatus{LANPrefixes: prefixes}); err != nil {
		t.Fatal(err)
	}
	share(home, "192.168.92.10")
	route(owner, homeDevice)
	if _, err := outsider.Routes(homeDevice); err == nil {
		t.Fatal("other account obtained an ordinary same-account route")
	}
	share(owner, "192.168.92.11")
	route(home, ownerDevice)
	t.Log("PASS family members could select ordinary account routes in both directions after sharing became available")
	t.Log("PASS unregistered wake recovered after setup, other account could neither request nor inspect it, and only the intended target heartbeat confirmed wake")
}
