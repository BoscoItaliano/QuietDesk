package managed

import (
	"strings"
	"testing"
	"time"

	"quietdesk/account/managed/signin"
	"quietdesk/account/wire"
)

func TestWindowsSignInDoesNotFollowAChangedNetworkOrListener(t *testing.T) {
	id := strings.Repeat("a", 64)
	binding := id
	state := "ready"
	r := Runtime{state: &enrollment{SignInBinding: id}, WindowsSignInProbe: func() signin.Status {
		return signin.Status{State: state, Options: []signin.Option{{Binding: binding, Address: "192.168.1.5:3389"}}}
	}}
	r.refreshSignIn()
	if r.signInAddress == "" || !r.status.WindowsSignInEnabled || r.status.WindowsSignInState != "ready" {
		t.Fatal("not ready")
	}
	r.nextReport = time.Now().Add(time.Minute)
	binding = strings.Repeat("b", 64)
	r.refreshSignIn()
	if r.signInAddress != "" || r.status.WindowsSignInState != "networkChanged" || !r.nextReport.IsZero() {
		t.Fatal("network change did not trigger withdrawal")
	}
	binding = id
	state = "nla"
	r.refreshSignIn()
	if r.signInAddress != "" || r.status.WindowsSignInState != "nla" {
		t.Fatal("ignored NLA setting")
	}
	state = "ready"
	r.refreshSignIn()
	if r.signInAddress == "" {
		t.Fatal("did not resume after recovery")
	}
	r.state.Retired = true
	r.refreshSignIn()
	if r.signInAddress != "" || r.status.WindowsSignInEnabled {
		t.Fatal("retired machine still enabled")
	}
}

func TestWindowsSignInRejectsObsoleteApproval(t *testing.T) {
	r := Runtime{state: &enrollment{Proposal: wire.ManagedMachineOwnerRequest{ID: "test-machine"}, Version: 2},
		status: Status{Machine: &wire.ManagedMachineStatus{CanPublishWindowsSignIn: true, State: wire.MachineBound,
			ManagedMachinePresence: wire.ManagedMachinePresence{OnlineRole: wire.MachineAgent, OnlineUntil: time.Now().Unix() + 45, ID: "test-machine", Version: 2}}},
		WindowsSignInProbe: func() signin.Status { t.Fatal("stale consent reached local inspection"); return signin.Status{} }}
	for _, c := range []Command{
		{Machine: "test-machine", Version: 2, ExpiresAt: time.Now().Unix() - 1},
		{Machine: "test-machine", Version: 1, ExpiresAt: time.Now().Unix() + 60},
		{Machine: "old", Version: 2, ExpiresAt: time.Now().Unix() + 60},
		{Machine: "test-machine", Version: 2, ExpiresAt: time.Now().Unix() + 600},
	} {
		c.Action = "windows-sign-in-enable"
		if r.configureSignIn(t.Context(), c) == nil {
			t.Fatal("obsolete request accepted")
		}
	}
}
