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

func TestDirectSessionTrafficConsole(t *testing.T) {
	f := newFixture(t, false)
	root := phaseBrowser(f, phaseAccount(t, f, "traffic-root", "superadmin"))
	operator := phaseAccount(t, f, "traffic-operator", "admin")
	admin := phaseBrowser(f, operator)
	only := phaseAccount(t, f, "traffic-only", "user")
	mixed := phaseAccount(t, f, "traffic-mixed", "user")
	member := phaseBrowser(f, mixed)
	day := f.clock().Unix() / 86400
	record := func(account string, offset, amount int64) {
		end := (day - offset) * 86400
		opsWrite(t, f, `INSERT INTO account_sessions(account_id,viewer_device,host_device,route,result,started_at,ended_at,viewer_started_at,received_at,bytes,direct_bytes)
 VALUES(?,'v','h','lan','ok',?,?,?,?,?,?)`, account, end-1, end, end-1, end, amount, amount)
	}
	record(only.ID, 0, 101)
	record(operator.ID, 0, 102)
	record(mixed.ID, 0, 103)
	record(mixed.ID, 6, 200)
	record(mixed.ID, 7, 400)
	opsWrite(t, f, `INSERT INTO relay_usage_daily(node,account,day,tcp,udp,seconds) VALUES('rtest',?,?,10,20,2)`, mixed.ID, day)
	opsWrite(t, f, `INSERT INTO public_derp_usage_daily(node,account,day,bytes,direct) VALUES('ptest',?,?,40,50)`, mixed.ID, day)
	check := func(b *browserFixture, path string, want, exclude []string) {
		t.Helper()
		body := b.get(path, http.StatusOK).body
		for _, s := range want {
			if !strings.Contains(body, s) {
				t.Errorf("%s missing %q", path, s)
			}
		}
		for _, s := range exclude {
			if strings.Contains(body, s) {
				t.Errorf("%s unexpected %q", path, s)
			}
		}
	}
	const today = "/admin/traffic?days=1"
	check(root, today, []string{">直连会话<", only.Username, "101 字节", "102 字节", "103 字节", "223 字节"}, []string{"423 字节"})
	check(root, "/admin/traffic?days=7&account=traffic-mixed", []string{"303 字节", "423 字节"}, []string{only.Username, operator.Username})
	check(root, today+"&node=rtest", []string{"30 字节", "暂无上报"}, []string{only.Username, "103 字节", "223 字节"})
	check(root, today+"&group=node", []string{"rtest", "ptest"}, []string{">直连会话<", "103 字节"})
	check(admin, today, []string{only.Username, "223 字节"}, []string{"102 字节"})
	check(member, "/me", []string{"今日流量（UTC）", "223 字节已上报", "平台中继 30 B · 每日上限"}, nil)
}
