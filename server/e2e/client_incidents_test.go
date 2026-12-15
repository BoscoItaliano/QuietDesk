package e2e

import (
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
)

func TestClientIncidentOptInAndRevocation(t *testing.T) {
	f := runServer(t)
	owner, err := f.service.Accounts.CreateAdmin(t.Context(), accounts.NewAccount{Username: "fixture-incidents", Password: password})
	if err != nil {
		t.Fatal(err)
	}
	d := openKernel(t, f.url, "Viewer")
	k := d.Kernel
	login := func() {
		t.Helper()
		if err := k.LoginPassword(kernel.PasswordLogin{Username: owner.Username, Password: password}); err != nil {
			t.Fatal(err)
		}
		waitSnapshot(t, k, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn })
	}
	login()
	s := k.Snapshot()
	if !s.Server.Features.ClientIncidents || s.TelemetryRevision != "" || k.DiagnosticConsent() != "" {
		t.Fatal("not disabled by default")
	}
	enabled := true
	p := kernel.TelemetryPreference{Enabled: &enabled, Server: s.Server.URL, DeviceUUID: s.Device.UUID, AccountID: s.Account.ID}
	e := wire.ClientIncident{Kind: "nativeCrash", Stage: "decode", Arch: "arm64", Reason: "accessViolation", Role: "viewer", Version: "1.0.0"}
	if k.SendIncident(t.Context(), "", e) == nil {
		t.Fatal("upload without consent")
	}
	for i := range 3 {
		bad := p
		switch i {
		case 0:
			bad.AccountID = "another"
		case 1:
			bad.DeviceUUID = "other"
		case 2:
			bad.Server = "https://other.invalid"
		}
		if _, err := k.SetTelemetry(bad); err == nil {
			t.Fatal("stale confirmation accepted")
		}
	}
	on, err := k.SetTelemetry(p)
	if err != nil || len(on.Revision) != 32 || k.Snapshot().TelemetryRevision != on.Revision {
		t.Fatal("consent failed", err)
	}
	k.Close()
	k, err = kernel.Open(d.opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(k.Close)
	waitSnapshot(t, k, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn })
	if k.DiagnosticConsent() != on.Revision {
		t.Fatal("consent lost across restart")
	}
	if err := k.SendIncident(t.Context(), on.Revision, e); err != nil {
		t.Fatal(err)
	}
	for range 50 {
		k.NoteConnectionFailure(on.Revision, "account.routes", kernel.ErrNetwork)
	}
	count := func() int {
		t.Helper()
		var n int
		if err := f.db.QueryRow("SELECT coalesce(sum(occurrences),0) FROM client_incident_counts").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end) && count() < 2; {
		time.Sleep(10 * time.Millisecond)
	}
	if count() != 2 {
		t.Fatal("failure coalescing")
	}
	enabled = false
	p.Revision = on.Revision
	if _, err := k.SetTelemetry(p); err != nil {
		t.Fatal(err)
	}
	enabled = true
	p.Revision = ""
	again, err := k.SetTelemetry(p)
	if err != nil || again.Revision == on.Revision || k.SendIncident(t.Context(), on.Revision, e) == nil {
		t.Fatal("old consent reused")
	}
	if err := k.Logout(t.Context()); err != nil {
		t.Fatal(err)
	}
	login()
	if k.Snapshot().TelemetryRevision != "" || k.SendIncident(t.Context(), again.Revision, e) == nil || count() != 2 {
		t.Fatal("telemetry crossed logout")
	}
}
