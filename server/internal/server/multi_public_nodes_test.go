package server

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/lines"
	"quietdesk/server/internal/testclient"
	"quietdesk/server/internal/testheadscale"
)

func TestMultiPublicNodesWebAdminAndSessionRouting(t *testing.T) {
	f := newFixture(t, false)
	admin := f.create("multi-admin")
	_ = admin
	hostAccount := f.create("multi-host")
	viewerAccount := f.create("multi-viewer")
	_ = hostAccount
	_ = viewerAccount

	headEast := testheadscale.New()
	t.Cleanup(headEast.Close)
	headWest := testheadscale.New()
	t.Cleanup(headWest.Close)

	instEast, err := f.service.Lines.UpsertInstance(t.Context(), lines.InstanceConfig{
		Instance: lines.Instance{Name: "华东节点", ControlURL: headEast.URL, Enabled: true,
			MaxAccounts: 16, MaxNodes: 32, GrantsEnabled: true, MaxActiveGrants: 8},
		APIKey: testheadscale.APIKey,
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	instWest, err := f.service.Lines.UpsertInstance(t.Context(), lines.InstanceConfig{
		Instance: lines.Instance{Name: "美西节点", ControlURL: headWest.URL, Enabled: true,
			MaxAccounts: 16, MaxNodes: 32, GrantsEnabled: true, MaxActiveGrants: 8},
		APIKey: testheadscale.APIKey,
	}, false)
	if err != nil {
		t.Fatal(err)
	}

	// Verify /server/info advertises publicNodeSelection feature.
	infoResp, err := f.test.Client().Get(f.test.URL + wire.APIPrefix + "/server/info")
	if err != nil {
		t.Fatal(err)
	}
	serverInfo := decodeResponse[wire.ServerInfo](t, infoResp, http.StatusOK)
	if !serverInfo.Features.PublicNodeSelection {
		t.Fatal("server/info did not advertise publicNodeSelection feature")
	}

	// Log in two public-nodes1 clients on separate accounts.
	host := f.device()
	host.Device.Caps = append(host.Device.Caps, wire.CapPublicNodes)
	hostLogin := f.logIn(host, "multi-host")

	viewer := f.device()
	viewer.Device.Caps = append(viewer.Device.Caps, wire.CapPublicNodes)
	viewerLogin := f.logIn(viewer, "multi-viewer")

	// Enroll & verify both clients on both public Headscale instances via HTTP API.
	enrollAndVerify := func(client *testclient.Client, login wire.LoginResponse, inst lines.Instance, head *testheadscale.Fake, ip string) {
		t.Helper()
		lineID := wire.PlatformLineID(inst.ID)
		enrolled := signed[wire.LineEnrollResponse](t, client, http.MethodPost, "/lines/"+lineID+"/enroll", wire.EmptyRequest{}, http.StatusOK)
		if enrolled.AuthKey == "" {
			t.Fatal("empty authKey")
		}
		var hsUser string
		if err := f.db.QueryRowContext(t.Context(), `SELECT hs_user_name FROM account_hs WHERE account_id=? AND instance_id=?`,
			login.Account.ID, inst.ID).Scan(&hsUser); err != nil {
			t.Fatalf("lookup hs_user_name: %v", err)
		}
		hostname := fmt.Sprintf("qd-%d", login.Device.NID)
		head.AddNode(hsUser, hostname, ip)
		reported := signed[wire.LineNodeResponse](t, client, http.MethodPost, "/lines/"+lineID+"/node",
			wire.LineNodeRequest{IP: ip, Hostname: hostname}, http.StatusOK)
		if !reported.OK || !reported.Verified {
			t.Fatalf("node verification failed: %+v", reported)
		}
	}
	enrollAndVerify(host, hostLogin, instEast, headEast, "100.64.10.2")
	enrollAndVerify(host, hostLogin, instWest, headWest, "100.64.20.2")
	enrollAndVerify(viewer, viewerLogin, instEast, headEast, "100.64.10.3")
	enrollAndVerify(viewer, viewerLogin, instWest, headWest, "100.64.20.3")

	// Report presence with real latencies: East sum = 15+18=33ms, West sum = 120+110=230ms.
	eastLine := wire.PlatformLineID(instEast.ID)
	westLine := wire.PlatformLineID(instWest.ID)
	signed[wire.PresenceResponse](t, host, http.MethodPost, "/presence", wire.PresenceRequest{
		Sharing: true, Port: 5908, AccountDirect: true, Caps: host.Device.Caps,
		IDConnect: &wire.IDConnectPresence{Accept: true},
		Lines: []wire.PresenceLine{
			{Line: eastLine, IP: "100.64.10.2", State: "running", LatencyMs: 18},
			{Line: westLine, IP: "100.64.20.2", State: "running", LatencyMs: 110},
		},
	}, http.StatusOK)
	signed[wire.PresenceResponse](t, viewer, http.MethodPost, "/presence", wire.PresenceRequest{
		Sharing: false, AccountDirect: true, Caps: viewer.Device.Caps,
		Lines: []wire.PresenceLine{
			{Line: eastLine, IP: "100.64.10.3", State: "running", LatencyMs: 15},
			{Line: westLine, IP: "100.64.20.3", State: "running", LatencyMs: 120},
		},
	}, http.StatusOK)

	// In auto mode, POST /sessions selects the optimal East node.
	offerAuto := signed[wire.SessionOffer](t, viewer, http.MethodPost, "/sessions",
		wire.CreateSessionRequest{Target: hostLogin.Device.NID}, http.StatusOK)
	if len(offerAuto.Routes) == 0 || offerAuto.Routes[0].Line != eastLine || offerAuto.Routes[0].IP != "100.64.10.2" {
		t.Fatalf("auto session did not pick optimal east node: %+v", offerAuto.Routes)
	}
	signed[wire.OKResponse](t, viewer, http.MethodPost, "/sessions/"+offerAuto.Session+"/end",
		wire.EndSessionRequest{Result: wire.SessionOK}, http.StatusOK)

	// Client override in fixed mode (allowClientOverride defaults true) forces West node via PreferredLine.
	offerFixed := signed[wire.SessionOffer](t, viewer, http.MethodPost, "/sessions",
		wire.CreateSessionRequest{Target: hostLogin.Device.NID, PreferredLine: westLine}, http.StatusOK)
	if len(offerFixed.Routes) == 0 || offerFixed.Routes[0].Line != westLine || offerFixed.Routes[0].IP != "100.64.20.2" {
		t.Fatalf("preferredLine fixed override did not pick west node: %+v", offerFixed.Routes)
	}
	signed[wire.OKResponse](t, viewer, http.MethodPost, "/sessions/"+offerFixed.Session+"/end",
		wire.EndSessionRequest{Result: wire.SessionOK}, http.StatusOK)

	// Verify same-account directory exposes peer latencyMs on multi-node platform lines.
	peerSame := f.device()
	peerSame.Device.Caps = append(peerSame.Device.Caps, wire.CapPublicNodes)
	f.logIn(peerSame, "multi-host")
	dir := signed[wire.DirectoryResponse](t, peerSame, http.MethodGet, "/devices", nil, http.StatusOK)
	foundEastLatency := false
	for _, dev := range dir.Devices {
		if dev.UUID == hostLogin.Device.UUID {
			for _, l := range dev.Lines {
				if l.Line == eastLine && l.LatencyMs == 18 {
					foundEastLatency = true
				}
			}
		}
	}
	if !foundEastLatency {
		t.Fatalf("directory did not expose peer latencyMs for multi-node line: %+v", dir.Devices)
	}

	// Verify Web Admin console /admin/networks updates routing mode & locks client override.
	browser := newBrowser(f)
	loginPage := browser.get("/login", http.StatusOK)
	browser.post("/login", url.Values{
		"csrf":     {hidden(t, loginPage.body, "csrf")},
		"username": {"multi-admin"},
		"password": {syntheticPass},
	}, http.StatusSeeOther)

	netPage := browser.get("/admin/networks", http.StatusOK)
	if !strings.Contains(netPage.body, "节点调度模式") || !strings.Contains(netPage.body, "华东节点") || !strings.Contains(netPage.body, "美西节点") {
		t.Fatal("/admin/networks missing scheduling mode panel or instances")
	}
	savedNet := browser.post("/admin/networks", url.Values{
		"csrf":        {hidden(t, netPage.body, "csrf")},
		"action":      {"routing"},
		"routingMode": {"fixed"},
		"fixedNodeID": {instWest.ID},
		// omit allowClientOverride => false (locked)
	}, http.StatusOK)
	if !strings.Contains(savedNet.body, "公共网络调度模式已保存") {
		t.Fatalf("expected save confirmation message on /admin/networks")
	}

	updatedNet := browser.get("/admin/networks", http.StatusOK)
	if !strings.Contains(updatedNet.body, "强制固定节点") {
		t.Fatal("/admin/networks did not show forced fixed node badge")
	}

	// Now that server locked fixed node to West, viewer asking for East via PreferredLine gets West!
	linesResp := signed[wire.LinesResponse](t, viewer, http.MethodGet, "/lines", nil, http.StatusOK)
	if linesResp.PublicNetwork == nil {
		t.Fatal("missing publicNetwork in /lines")
	}
	mode, fixedID, allow := linesResp.PublicNetwork.Effective()
	if mode != wire.PublicNetworkModeFixed || fixedID != instWest.ID || allow {
		t.Fatalf("unexpected locked policy from /lines: mode=%q fixed=%q allow=%v", mode, fixedID, allow)
	}

	offerLocked := signed[wire.SessionOffer](t, viewer, http.MethodPost, "/sessions",
		wire.CreateSessionRequest{Target: hostLogin.Device.NID, PreferredLine: eastLine}, http.StatusOK)
	if len(offerLocked.Routes) == 0 || offerLocked.Routes[0].Line != westLine {
		t.Fatalf("locked server fixed policy was bypassed by preferredLine: %+v", offerLocked.Routes)
	}
	signed[wire.OKResponse](t, viewer, http.MethodPost, "/sessions/"+offerLocked.Session+"/end",
		wire.EndSessionRequest{Result: wire.SessionOK}, http.StatusOK)

	// A rejected change to the fixed instance must leave the upstream ACL intact.
	before := headWest.Policy()
	disable := func(id string) string {
		t.Helper()
		return phaseRequest(browser, "/admin/networks", url.Values{"action": {"disable"}, "id": {id}}, http.StatusOK).body
	}
	if !strings.Contains(disable(instWest.ID), "请先更改调度模式") || headWest.Policy() != before {
		t.Fatal("attempt to disable the fixed instance was not rejected before changing its policy")
	}
	phaseRequest(browser, "/admin/networks", url.Values{"action": {"routing"}, "routingMode": {"auto"}}, http.StatusOK)
	for _, id := range []string{instEast.ID, instWest.ID} {
		if !strings.Contains(disable(id), "实例已停用") {
			t.Fatal("failed to disable public instance")
		}
	}
	// Both devices still advertise the old addresses. Neither may be returned to a peer.
	after := signed[wire.DirectoryResponse](t, peerSame, http.MethodGet, "/devices", nil, http.StatusOK)
	if after.Rev <= dir.Rev {
		t.Fatal("no directory revision after disabling the public instances")
	}
	for _, device := range after.Devices {
		if len(device.Lines) != 0 {
			t.Fatalf("disabled public lines remained in the directory: %+v", device.Lines)
		}
	}
}
