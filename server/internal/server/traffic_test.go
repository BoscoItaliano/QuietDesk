package server

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"quietdesk/account/wire"
)

func TestPublicDERPUsageAndTrafficConsole(t *testing.T) {
	f := newFixture(t, false)
	admin := phaseBrowser(f, phaseAccount(t, f, "traffic-admin", "superadmin"))
	account := phaseAccount(t, f, "traffic-member", "user")
	device := f.device()
	login := f.logIn(device, account.Username)
	member := phaseBrowser(f, account)
	member.get("/admin/traffic", http.StatusForbidden)
	if !sessionFeatures(t, f).PublicDERPUsage {
		t.Fatal("new clients cannot discover usage reporting")
	}
	head, instance := sessionHeadscale(t, f, 0)
	day := f.clock().Unix() / 86400
	sample := wire.PublicDERPUsageRequest{ControlURL: instance.ControlURL, Day: day, Bytes: 130, Boot: "00112233-4455-4677-8899-aabbccddeeff"}
	const path = "/lines/platform/usage"
	fail(t, device, http.MethodPost, path, sample, wire.CodeNotAllowed)
	verifiedNode(t, f, head, device, login, "100.64.0.10")
	wrongNode := sample
	wrongNode.ControlURL = "https://other.example"
	fail(t, device, http.MethodPost, path, wrongNode, wire.CodeNotAllowed)
	report := sample
	for _, amount := range []int64{100, 130, 130, 100} {
		report.Bytes = amount
		signed[wire.OKResponse](t, device, http.MethodPost, path, report, http.StatusOK)
	}
	multi := "/lines/" + wire.PlatformLineID(instance.ID)
	verified := signed[wire.LineNodeResponse](t, device, http.MethodPost, multi+"/node", wire.LineNodeRequest{
		IP: "100.64.0.10", Hostname: fmt.Sprintf("qd-%d", login.Device.NID),
	}, http.StatusOK)
	if !verified.Verified {
		t.Fatal("multi-node registration did not verify the same device")
	}
	report.Boot = "00112233-4455-4677-8899-111111111111"
	report.Bytes = 7
	signed[wire.OKResponse](t, device, http.MethodPost, multi+"/usage", report, http.StatusOK)
	report.Day = day - 1
	report.Bytes = 11
	signed[wire.OKResponse](t, device, http.MethodPost, multi+"/usage", report, http.StatusOK)
	assertScalar(t, f, "SELECT sum(bytes) FROM public_derp_usage_daily", 148)
	// A direct session reports no DERP bytes; its peer-to-peer egress is kept apart and never lowered by an older client.
	report.Day, report.Bytes, report.Direct = day, 7, 4096
	signed[wire.OKResponse](t, device, http.MethodPost, multi+"/usage", report, http.StatusOK)
	report.Direct = 0
	signed[wire.OKResponse](t, device, http.MethodPost, multi+"/usage", report, http.StatusOK)
	assertScalar(t, f, "SELECT sum(bytes) FROM public_derp_usage_daily", 148)
	assertScalar(t, f, "SELECT sum(direct) FROM public_derp_usage_daily", 4096)
	assertScalar(t, f, "SELECT count(*) FROM relay_usage_daily", 0)
	if _, err := f.db.Exec(`INSERT INTO relay_usage_daily(node,account,day,tcp,udp,seconds) VALUES('rarchived',?,?,10,20,2)`,
		login.Account.ID, day); err != nil {
		t.Fatal(err)
	}
	view := admin.get("/admin/traffic?days=1&account=traffic-member", http.StatusOK).body
	for _, expected := range []string{"traffic-member", "137 字节", "30 字节", "4096 字节", "4263 字节"} {
		if !strings.Contains(view, expected) {
			t.Fatalf("missing %q in today's combined account traffic", expected)
		}
	}
	nodes := admin.get("/admin/traffic?group=node&days=7&node="+instance.ID, http.StatusOK).body
	if !strings.Contains(nodes, instance.Name) || !strings.Contains(nodes, "148 字节") || strings.Contains(nodes, "rarchived") {
		t.Fatal("node filter or UTC period did not separate public traffic")
	}
	if _, err := f.db.Exec("DELETE FROM accounts WHERE id=?", login.Account.ID); err != nil {
		t.Fatal(err)
	}
	assertScalar(t, f, "SELECT count(*) FROM public_derp_usage_series", 0)
	assertScalar(t, f, "SELECT sum(bytes) FROM public_derp_usage_daily WHERE account=''", 148)
}
