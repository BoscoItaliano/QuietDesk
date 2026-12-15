package e2e

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"

	"quietdesk/account/kernel"
	"quietdesk/account/managed"
	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/auth"
)

// A second personal device checks a Windows machine while its desktop app is
// closed. No pairing secret or account login is transferred to the service.
func TestWindowsBootCheckWithRestartedMachineAndStoppedDesktop(t *testing.T) {
	f := runServer(t)
	ctx := t.Context()
	const username = "windows-probe-owner"
	if _, err := f.service.Accounts.CreateAdmin(ctx, accounts.NewAccount{Username: username, Password: password}); err != nil {
		t.Fatal(err)
	}
	viewer := openKernel(t, f.url, "Desktop viewer")
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	desktop, err := kernel.Open(kernel.Options{StateDir: filepath.Join(t.TempDir(), "account"), StorageKey: key, Foreground: true,
		DefaultServer: f.url, AllowLoopbackHTTP: true, Device: kernel.DeviceMetadata{
			Name: "Windows console", Platform: "windows", Model: "Fixture", OSVersion: "11", AppVersion: "0.8.0",
			Caps: []string{"host", "viewer", "qdax1", "scope-full1"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(desktop.Close)
	for _, k := range []*kernel.Kernel{viewer.Kernel, desktop} {
		if err := k.LoginPassword(kernel.PasswordLogin{Username: username, Password: password}); err != nil {
			t.Fatal(err)
		}
		waitSnapshot(t, k, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn && s.Server.Features.WindowsBootCheck })
	}
	target := desktop.Snapshot().Device.UUID
	dir := t.TempDir()
	seal := func(b []byte) ([]byte, error) { return append([]byte(nil), b...), nil }
	load := func() *managed.Runtime {
		t.Helper()
		r := &managed.Runtime{Private: dir, Control: dir, Public: dir, Seal: seal, Open: seal, AllowLoopback: true}
		t.Cleanup(r.Close)
		if err := r.Load(); err != nil {
			t.Fatal(err)
		}
		return r
	}
	tick := func(r *managed.Runtime, command *managed.Command) managed.Status {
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
		if status.Error != nil || status.ReportError != nil {
			t.Fatal("agent rejected command or failed to report")
		}
		return status
	}
	r := load()
	state := tick(r, &managed.Command{ID: "setup", Action: "provision", Server: f.url, Device: target})
	if state.Reservation == nil {
		t.Fatal("no reservation")
	}
	machine, err := viewer.ManageMachine(ctx, *state.Reservation)
	if err != nil {
		t.Fatal(err)
	}
	tick(r, &managed.Command{ID: "proof", Action: "prove", Machine: machine.ID, Version: machine.Version})
	manage := func(req wire.ManagedMachineOwnerRequest) wire.ManagedMachineStatus {
		t.Helper()
		res, err := viewer.ManageMachine(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	manage(wire.ManagedMachineOwnerRequest{Action: wire.MachineConfirm, ID: machine.ID, Version: machine.Version})
	desktop.Close()
	r.Close()
	r = load()
	if s := tick(r, nil); s.Machine == nil || s.Machine.OnlineRole != wire.MachineAgent {
		t.Fatal("missing boot heartbeat")
	}
	id, err := auth.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	check := wire.ManagedMachineOwnerRequest{Action: wire.MachineCheckBoot, ID: machine.ID, Version: machine.Version, DeviceUUID: target, CheckID: id}
	pending := manage(check)
	if pending.BootCheck == nil || pending.BootCheck.RespondedAt != 0 {
		t.Fatal("heartbeat mistaken for response")
	}
	r.Close()
	r = load()
	s := tick(r, nil)
	if s.Machine == nil || s.Machine.BootChallenge != "" || s.Machine.BootCheck != nil {
		t.Fatal("private challenge leaked to status")
	}
	check.Action = wire.MachineReadBootCheck
	confirmed := manage(check)
	if confirmed.BootCheck == nil || confirmed.BootCheck.ID != id || confirmed.BootCheck.RespondedAt == 0 || confirmed.OnlineRole != wire.MachineAgent {
		t.Fatal("no confirmed machine-only response")
	}
	if _, err := os.Stat(filepath.Join(dir, "identity.dat")); err != nil {
		t.Fatal(err)
	}
	if err := r.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := viewer.ManageMachine(ctx, check); err == nil {
		t.Fatal("stopped service supplied fresh proof")
	}
}
