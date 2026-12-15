package wire

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWindowsSignInAddress(t *testing.T) {
	for _, value := range []string{"10.0.0.1:3389", "172.16.12.34:10000", "192.168.10.250:65535", "100.64.0.1:3389"} {
		if !ValidWindowsSignInAddress(value) {
			t.Errorf("rejected private endpoint %q", value)
		}
	}
	for _, value := range []string{"", "10.0.0.1", "169.254.10.1:3389", "10.0.0.1:03389", "127.0.0.1:3389", "[::ffff:10.0.0.1]:3389",
		"192.168.0.1:0", "10.0.0.1:65536", "10.0.0.1:3389\r\nfoo", "10.0.0.1:3389 /admin",
		"example.org:3389", "0.0.0.0:3389", "8.8.8.8:3389", "100.128.0.1:3389", "100.63.0.1:3389", "172.32.0.1:3389"} {
		if ValidWindowsSignInAddress(value) {
			t.Errorf("accepted untrusted input %q", value)
		}
	}
}

func TestWindowsSignInOnlyDuringAgentLease(t *testing.T) {
	p := ManagedMachinePresence{ID: "11111111-1111-4111-8111-111111111111", Version: 1, LastSeen: 10, OnlineUntil: 100,
		LastRole: MachineAgent, OnlineRole: MachineAgent, WindowsSignIn: true}
	if !p.Valid() || !p.At(99).WindowsSignIn || p.At(100).WindowsSignIn {
		t.Fatal("expiry did not match the machine lease")
	}
	p.OnlineUntil++
	if p.Valid() {
		t.Fatal("accepted an extended lease")
	}
	p.LastRole, p.OnlineRole, p.OnlineUntil = MachineHost, MachineHost, 100
	if p.Valid() || p.At(20).WindowsSignIn {
		t.Fatal("a generic host lease authorized Windows sign-in")
	}
	for _, obj := range []any{ManagedMachineRuntimeRequest{Version: 1, Role: MachineAgent}, ManagedMachineStatus{}, ManagedMachinePresence{}} {
		raw, err := json.Marshal(obj)
		if err != nil || strings.Contains(strings.ToLower(string(raw)), "windowssignin") {
			t.Fatalf("unexpected legacy field %s, %v", raw, err)
		}
	}
}
