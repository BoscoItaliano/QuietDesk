package server

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	protocol "quietdesk/relay"
	"quietdesk/server/internal/relay"
)

func TestRelayManagementProxyPolicy(t *testing.T) {
	f := newFixtureWithOptions(t, false, func(_ *fixture, o *Options) { o.PublicURL = "https://manager.example" })
	f.now.Store(time.Now().Unix())
	const page = "/admin/relays"
	const mint = "/admin/node-enrollment/relay"
	const proxy = "http://proxy1.example:3128"
	root := phaseBrowser(f, phaseAccount(t, f, "proxy-root", "superadmin"))
	admin := phaseBrowser(f, phaseAccount(t, f, "proxy-admin", "admin"))
	anonymous := newBrowser(f)
	keys := map[string][]byte{}
	for _, id := range []string{"ra", "rb"} {
		_, usageKey, err := f.service.Relay.Register(t.Context(), relay.Node{ID: id, Name: id, Address: "tls://" + id + ".example:7443", Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		keys[id], _ = hex.DecodeString(usageKey)
	}
	if err := f.service.Relay.SetAutoUpdate(t.Context(), "ra", false); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"id": {"ra"}, "action": {"management-proxy"}, "managementProxy": {proxy}}
	phaseRequest(admin, page, form, http.StatusForbidden)
	form.Del("csrf")
	root.post(page, form, http.StatusForbidden)
	form.Set("managementProxy", "http://user@proxy1.example:3128")
	phaseRequest(root, page, form, http.StatusBadRequest)
	form.Set("managementProxy", proxy)
	view := phaseRequest(root, page, form, http.StatusOK).body
	if !strings.Contains(view, proxy) || !strings.Contains(view, "等待心跳确认") || !strings.Contains(view, "生成迁移命令") {
		t.Fatal("per-node proxy not available on the superadmin page")
	}
	if view := admin.get(page, http.StatusOK).body; strings.Contains(view, proxy) || strings.Contains(view, "保存代理") {
		t.Fatal("read-only operator received a proxy address or proxy controls")
	}
	assertScalar(t, f, "SELECT count(*) FROM relay_nodes WHERE management_proxy IS NULL", 1)
	assertScalar(t, f, "SELECT count(*) FROM audit WHERE action='relay.management-proxy' AND target='ra' AND actor_kind='admin'", 1)
	beat := protocol.Heartbeat{Version: 1, Boot: reportNonce(t)}
	get := func(id string, key []byte, status int) *string {
		return postHeartbeat(t, f, id, "QuietDesk relay heartbeat v1", beat, reportNonce(t), key, status).ManagementProxy
	}
	if get("ra", keys["ra"], http.StatusOK) != nil {
		t.Fatal("sent a new setting to an old client")
	}
	beat.ProxyRoute = "direct"
	get("ra", keys["rb"], http.StatusUnauthorized)
	if get("rb", keys["rb"], http.StatusOK) != nil {
		t.Fatal("settings crossed node boundaries")
	}
	if got := get("ra", keys["ra"], http.StatusOK); got == nil || *got != proxy {
		t.Fatal("proxy must be delivered independently of automatic updates")
	}
	beat.ProxyIssue = "unreachable"
	get("ra", keys["ra"], http.StatusOK)
	if !strings.Contains(root.get(page, http.StatusOK).body, "新线路试连失败") {
		t.Fatal("failed switch was not shown to the operator")
	}
	beat.ProxyRoute, beat.ProxyIssue = protocol.ProxyRouteID(proxy), ""
	get("ra", keys["ra"], http.StatusOK)
	if !strings.Contains(root.get(page, http.StatusOK).body, "节点已确认使用代理") {
		t.Fatal("missing live proxy confirmation")
	}
	beat.ProxyRoute = "bad"
	get("ra", keys["ra"], http.StatusBadRequest)
	beat.ProxyRoute = "direct"
	migration := url.Values{"id": {"ra"}, "name": {"ra"}, "address": {"tls://ra.example:7443"},
		"migrate": {"1"}, "managementProxy": {"http://unrelated.example:3128"},
		"csrf": {hidden(t, root.get(page, http.StatusOK).body, "csrf")}}
	var result struct{ Ticket, Command string }
	if json.Unmarshal([]byte(root.post(mint, migration, http.StatusOK).body), &result) != nil ||
		!strings.Contains(result.Command, "QUIETDESK_RELAY_MANAGEMENT_PROXY='"+proxy+"'") ||
		!strings.Contains(result.Command, "export https_proxy=") || strings.Contains(result.Command, "unrelated.example") ||
		strings.Index(result.Command, "export https_proxy=") > strings.Index(result.Command, "curl -q") {
		t.Fatal("migration did not use the stored proxy for the first download")
	}
	form.Set("managementProxy", "")
	phaseRequest(root, page, form, http.StatusOK)
	if got := get("ra", keys["ra"], http.StatusOK); got == nil || *got != "" {
		t.Fatal("clearing a proxy must explicitly request direct HTTPS")
	}
	anonymous.post("/node-enrollment/relay-image/amd64", url.Values{"ticket": {result.Ticket}}, http.StatusForbidden)
	if err := f.service.Relay.SetEnabled(t.Context(), "ra", false); err != nil {
		t.Fatal(err)
	}
	if get("ra", keys["ra"], http.StatusOK) != nil {
		t.Fatal("disabled node received a new policy")
	}
	if strings.Contains(f.logs.output(), proxy) || strings.Contains(admin.get("/admin/audit?q=relay.management-proxy", http.StatusOK).body, proxy) {
		t.Fatal("proxy address escaped into audit or request logs")
	}
}

func TestNewRelayProxyEnrollment(t *testing.T) {
	f := newFixtureWithOptions(t, false, func(_ *fixture, o *Options) { o.PublicURL = "https://manager.example" })
	f.now.Store(time.Now().Unix())
	root := phaseBrowser(f, phaseAccount(t, f, "proxy-enroll", "superadmin"))
	const page = "/admin/relays"
	const mint = "/admin/node-enrollment/relay"
	const proxy = "http://bootstrap.example:3128"
	address, pin, _ := startPlatformRelayFixture(t, f, "rproxy")
	form := url.Values{"id": {"rproxy"}, "name": {"Proxy node"}, "address": {address},
		"managementProxy": {"http://proxy.example:80/path"}, "csrf": {hidden(t, root.get(page, http.StatusOK).body, "csrf")}}
	root.post(mint, form, http.StatusBadRequest)
	form.Set("managementProxy", proxy)
	var result struct{ Ticket, Command string }
	if json.Unmarshal([]byte(root.post(mint, form, http.StatusOK).body), &result) != nil ||
		!strings.Contains(result.Command, proxy) || !strings.Contains(result.Command, "no_proxy=''") {
		t.Fatal("installer did not get the explicit proxy override")
	}
	newBrowser(f).post("/node-enrollment/redeem", url.Values{"ticket": {result.Ticket}, "kind": {"relay"}, "credential": {pin}}, http.StatusOK)
	saved, err := f.service.Relay.Get(t.Context(), "rproxy")
	if err != nil || saved.ManagementProxy == nil || *saved.ManagementProxy != proxy {
		t.Fatal("proxy missing after enrollment")
	}
}
