package e2e

import (
	"crypto/rand"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/managed"
	"quietdesk/account/managed/signin"
	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
)

// Synthetic listener observations and isolated state; the machine worker,
// owner, account HTTP server, signed requests and SQLite directory are real.
func TestWindowsSignInBeforeDesktopAndAfterWorkerRestart(t *testing.T) {
	f := runServer(t)
	ctx := t.Context()
	const user = "windows-sign-in-owner"
	if _, err := f.service.Accounts.CreateAdmin(ctx, accounts.NewAccount{Username: user, Password: password}); err != nil {
		t.Fatal(err)
	}
	owner := openKernel(t, f.url, "Viewer")
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	desktop, err := kernel.Open(kernel.Options{StateDir: filepath.Join(t.TempDir(), "account"), StorageKey: key, Foreground: true,
		DefaultServer: f.url, AllowLoopbackHTTP: true, Clock: quickPoll{},
		Device: kernel.DeviceMetadata{Name: "Windows PC", Platform: "windows", Model: "Fixture", OSVersion: "11", AppVersion: "0.8.0", Caps: []string{"host", "viewer", "qdax1", "scope-full1"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(desktop.Close)
	for _, client := range []*kernel.Kernel{owner.Kernel, desktop} {
		if err := client.LoginPassword(kernel.PasswordLogin{Username: user, Password: password}); err != nil {
			t.Fatal(err)
		}
		waitSnapshot(t, client, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn })
	}
	personal := desktop.Snapshot().Device.UUID
	dir := t.TempDir()
	bytesCopy := func(b []byte) ([]byte, error) { return append([]byte(nil), b...), nil }
	binding := strings.Repeat("a", 64)
	address := "192.168.2.4:3389"
	agent := func() *managed.Runtime {
		r := &managed.Runtime{Private: dir, Public: dir, Control: dir, Seal: bytesCopy, Open: bytesCopy, AllowLoopback: true,
			WindowsSignInProbe: func() signin.Status {
				return signin.Status{State: "ready", Options: []signin.Option{{Binding: binding, Interface: "Synthetic LAN", Address: address}}}
			}}
		t.Cleanup(r.Close)
		if err := r.Load(); err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := agent()
	tick := func(c *managed.Command) managed.Status {
		t.Helper()
		if c != nil {
			if err := managed.Write(filepath.Join(dir, "command.json"), c); err != nil {
				t.Fatal(err)
			}
		}
		if err := r.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		var s managed.Status
		if err := managed.Read(filepath.Join(dir, "status.json"), &s); err != nil || s.Error != nil {
			t.Fatalf("worker status: %v, %v", err, s.Error)
		}
		return s
	}
	proposal := tick(&managed.Command{ID: "one", Action: "provision", Device: personal, Server: f.url}).Reservation
	if proposal == nil {
		t.Fatal("missing proposal")
	}
	pending, err := owner.ManageMachine(ctx, *proposal)
	if err != nil {
		t.Fatal(err)
	}
	tick(&managed.Command{ID: "two", Action: "prove", Machine: pending.ID, Version: pending.Version})
	request := wire.ManagedMachineOwnerRequest{ID: pending.ID, Version: pending.Version, Action: wire.MachineConfirm}
	if _, err := owner.ManageMachine(ctx, request); err != nil {
		t.Fatal(err)
	}
	request.Action, request.DeviceUUID = wire.MachineWindowsSignIn, personal
	if s := tick(nil); s.Machine == nil || !s.Machine.CanPublishWindowsSignIn || s.Machine.WindowsSignIn || s.WindowsSignInEnabled {
		t.Fatalf("initial %+v", s)
	}
	if _, err := owner.ManageMachine(ctx, request); err == nil {
		t.Fatal("sign-in enabled by default")
	}
	if s := tick(&managed.Command{ID: "three", Action: "windows-sign-in-enable", Machine: pending.ID, Version: pending.Version, Interface: binding, ExpiresAt: time.Now().Unix() + 60}); !s.WindowsSignInEnabled || !s.Machine.WindowsSignIn {
		t.Fatalf("not enabled: %+v", s)
	}
	lookup := func(want string) {
		t.Helper()
		reply, err := owner.ManageMachine(ctx, request)
		if want == "" && err == nil || want != "" && (err != nil || reply.WindowsSignInAddress != want) {
			t.Fatalf("unexpected lookup: %+v, %v", reply, err)
		}
	}
	lookup(address)
	desktop.Close()
	if err := r.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	lookup("")
	r.Close()
	r = agent()
	address = "192.168.2.9:3389"
	if s := tick(nil); s.Machine == nil || !s.Machine.WindowsSignIn || s.WindowsSignInState != "ready" {
		t.Fatalf("failed recovery: %+v", s)
	}
	lookup(address)
	waitSnapshot(t, owner.Kernel, func(s kernel.Snapshot) bool {
		for _, d := range s.Devices {
			if d.UUID == personal && d.ManagedMachine != nil && d.ManagedMachine.WindowsSignIn {
				return d.Status != "connectable"
			}
		}
		return false
	})
	binding = strings.Repeat("b", 64)
	if s := tick(nil); s.Machine.WindowsSignIn || s.WindowsSignInState != "networkChanged" {
		t.Fatalf("still advertising %+v", s)
	}
	lookup("")
	binding = strings.Repeat("a", 64)
	tick(nil)
	lookup(address)
	tick(&managed.Command{ID: "four", Action: "windows-sign-in-disable", Machine: pending.ID})
	lookup("")
	r.Close()
	r = agent()
	if s := tick(nil); s.WindowsSignInEnabled || s.Machine.WindowsSignIn {
		t.Fatal("disabled entry reappeared")
	}
	lookup("")
}
