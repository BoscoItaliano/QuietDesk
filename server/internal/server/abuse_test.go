package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/testclient"
)

const abusePagePath = "/admin/abuse"

func TestDeviceBanMatchesEitherSignedIdentityAndKeepsOrdinaryRevocation(t *testing.T) {
	f := newFixture(t, false)
	admin := phaseBrowser(f, phaseAccount(t, f, "device-ban-admin", "admin"))
	phaseAccount(t, f, "device-ban-user", "user")
	victim := f.device()
	original := f.logIn(victim, "device-ban-user")
	other, _ := sessionDevice(f, "device-ban-other")
	ban := url.Values{"action": {"ban-device"}, "id": {victim.Device.UUID}}
	admin.post(abusePagePath, ban, http.StatusForbidden)
	phaseRequest(admin, abusePagePath, ban, http.StatusSeeOther)
	fail(t, victim, http.MethodGet, "/devices", nil, wire.CodeDeviceRevoked)
	login := func(client *testclient.Client, username string) {
		t.Helper()
		fail(t, client, http.MethodPost, "/auth/login", wire.LoginRequest{
			Username: username, Password: syntheticPass, Device: client.Device,
		}, wire.CodeAccountDisabled)
	}
	login(victim, "device-ban-user")
	sameKey := f.device()
	sameKey.Key, sameKey.Device.SignPub = victim.Key, victim.Device.SignPub
	login(sameKey, "device-ban-other")
	sameID := f.device()
	sameID.Device.UUID = victim.Device.UUID
	login(sameID, "device-ban-other")
	signed[wire.DirectoryResponse](t, other, http.MethodGet, "/devices", nil, http.StatusOK)
	phaseRequest(admin, abusePagePath, url.Values{"action": {"unban-device"}, "id": {victim.Device.UUID}}, http.StatusSeeOther)
	if restored := f.logIn(victim, "device-ban-user"); restored.Device.NID != original.Device.NID {
		t.Fatal("lifting a device ban changed its stable ID")
	}
	signed[wire.DeviceRemoveResponse](t, victim, http.MethodDelete, "/devices/"+victim.Device.UUID, nil, http.StatusOK)
	if restored := f.logIn(victim, "device-ban-user"); restored.Device.NID != original.Device.NID {
		t.Fatal("ordinary removal acquired ban semantics")
	}
}

func TestAccountBanDeliversSignedOutAndDeletesPublicNodesBeforeExpiry(t *testing.T) {
	f := newFixture(t, false)
	f.now.Store(time.Now().UTC().Truncate(time.Minute).Unix())
	admin := phaseBrowser(f, phaseAccount(t, f, "account-ban-admin", "admin"))
	head, _ := sessionHeadscale(t, f, 2)
	phaseAccount(t, f, "account-ban-owner", "user")
	owner := f.device()
	login := f.logIn(owner, "account-ban-owner")
	peer := f.device()
	other := f.logIn(peer, "account-ban-owner")
	verifiedNode(t, f, head, owner, login, "100.64.0.110")
	verifiedNode(t, f, head, peer, other, "100.64.0.111")
	publishPresence(t, owner, hostReport())
	publishPresence(t, peer, hostReport())
	first, second := startPoll(t, owner, currentCursor(t, owner), 25), startPoll(t, peer, currentCursor(t, peer), 25)
	waitForPolls(t, f.service.EventStream, 2)
	expires := f.clock().UTC().Add(2 * time.Minute)
	start := time.Now()
	phaseRequest(admin, abusePagePath, url.Values{"action": {"ban-account"}, "id": {login.Account.ID},
		"reason": {"合成封禁说明"}, "expiresAt": {expires.Format("2006-01-02T15:04")}}, http.StatusSeeOther)
	for _, poll := range []<-chan receivedPoll{first, second} {
		remaining := time.Until(start.Add(2 * time.Second))
		reply := decodeResponse[wire.EventsResponse](t, receivePoll(t, poll, remaining), http.StatusOK)
		var event wire.AccountSignedOutEvent
		if len(reply.Events) != 1 || reply.Events[0].Type != wire.EventAccountSignedOut ||
			json.Unmarshal(reply.Events[0].Data, &event) != nil || event.Reason != "account_banned" {
			t.Fatal("an online device did not receive its committed account ban sign-out")
		}
	}
	t.Logf("two signed-in devices received the terminal event in %s", time.Since(start).Truncate(time.Millisecond))
	// Run the same durable cleanup worker entry point used by the server lifecycle.
	if err := f.service.Lines.Clean(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, _, nodes, keys := head.Stats(); nodes != 0 || keys != 0 {
		t.Fatal("public Headscale nodes or enrollment keys survived the committed cleanup")
	}
	t.Logf("public Headscale cleanup verified in %s", time.Since(start).Truncate(time.Millisecond))
	fail(t, owner, http.MethodGet, "/events", nil, wire.CodeDeviceRevoked)
	fail(t, owner, http.MethodPost, "/auth/login", wire.LoginRequest{
		Username: login.Account.Username, Password: syntheticPass, Device: owner.Device,
	}, wire.CodeAccountDisabled)
	if err := f.service.Accounts.SetDisabled(t.Context(), login.Account.ID, false, "127.0.0.1"); !isCode(err, wire.CodeAccountDisabled) {
		t.Fatal("legacy status toggle bypassed an active disciplinary ban")
	}
	f.now.Store(expires.Unix())
	if err := f.service.Abuse.ExpireAccountBans(t.Context()); err != nil {
		t.Fatal(err)
	}
	fail(t, owner, http.MethodPost, "/device/cert", wire.EmptyRequest{}, wire.CodeDeviceRevoked)
	if restored := f.logIn(owner, login.Account.Username); restored.Device.NID != login.Device.NID {
		t.Fatal("temporary ban did not restore eligibility with the original device identity")
	}
	f.assertLogSafe("合成封禁说明", syntheticPass)
}

func TestIPBlocksUseOrdinaryLimitResponseAndExpire(t *testing.T) {
	f := newFixture(t, false)
	admin := phaseBrowser(f, phaseAccount(t, f, "ip-block-admin", "admin"))
	f.update(func(settings *config.Settings) { settings.Limits.LoginIP = config.Bucket{Count: 1, Seconds: 60} })
	pow := func(remote string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, wire.APIPrefix+"/pow/challenge", strings.NewReader(`{"purpose":"login"}`))
		req.RemoteAddr = remote
		req.Header.Set("Content-Type", "application/json")
		result := httptest.NewRecorder()
		f.test.Config.Handler.ServeHTTP(result, req)
		return result
	}
	if response := pow("[2001:db8:1::5]:43210"); response.Code != http.StatusOK {
		t.Fatal("ordinary proof challenge was unavailable")
	}
	normal := pow("[2001:db8:1::5]:43210")
	expires := f.clock().UTC().Truncate(time.Minute).Add(2 * time.Minute)
	phaseRequest(admin, abusePagePath, url.Values{"action": {"block-ip"}, "prefix": {"2001:db8:2::dead/64"},
		"expiresAt": {expires.Format("2006-01-02T15:04")}}, http.StatusSeeOther)
	blocked := pow("[2001:db8:2::1]:43210")
	if normal.Code != http.StatusTooManyRequests || blocked.Code != normal.Code || blocked.Body.String() != normal.Body.String() {
		t.Fatal("IP block disclosed a different denial from ordinary throttling")
	}
	if response := pow("[2001:db8:3::1]:43210"); response.Code != http.StatusOK {
		t.Fatal("neighboring IPv6 range was blocked")
	}
	phaseRequest(admin, abusePagePath, url.Values{"action": {"block-ip"}, "prefix": {"192.0.2.64/26"}}, http.StatusSeeOther)
	if response := pow("[::ffff:192.0.2.65]:43210"); response.Code != http.StatusTooManyRequests {
		t.Fatal("mapped IPv4 did not match its block")
	}
	if response := pow("192.0.2.128:43210"); response.Code != http.StatusOK {
		t.Fatal("IPv4 range included an address outside its prefix")
	}
	f.now.Store(expires.Unix())
	if response := pow("[2001:db8:2::1]:43210"); response.Code != http.StatusOK {
		t.Fatal("expired IP block still denied a request")
	}
	phaseRequest(admin, abusePagePath, url.Values{"action": {"block-ip"}, "prefix": {"127.0.0.1"}}, http.StatusSeeOther)
	public := newBrowser(f)
	public.get("/login", http.StatusTooManyRequests)
	fail(t, f.device(), http.MethodPost, "/auth/device-approval/poll",
		wire.DeviceApprovalPollRequest{PollToken: "fixture"}, wire.CodeRateLimited)
	admin.get(abusePagePath, http.StatusOK)
}

func TestAbuseSettingsPOWPurposesAndBlockedEmailRegistration(t *testing.T) {
	f := newFixture(t, true)
	root := phaseBrowser(f, phaseAccount(t, f, "policy-abuse-root", "superadmin"))
	admin := phaseBrowser(f, phaseAccount(t, f, "policy-abuse-admin", "admin"))
	admin.get("/admin/settings", http.StatusForbidden)
	phaseRequest(root, "/admin/settings", url.Values{"action": {"abuse-policy"}, "pow-register": {"9"},
		"pow-deviceCode": {"10"}, "reportAccount": {"6"}}, http.StatusOK)
	for purpose, bits := range map[wire.POWPurpose]int{wire.POWRegister: 9, wire.POWLogin: 8, wire.POWForgot: 8, wire.POWDeviceCode: 10} {
		req := httptest.NewRequest(http.MethodPost, wire.APIPrefix+"/pow/challenge", strings.NewReader(`{"purpose":"`+string(purpose)+`"}`))
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		f.test.Config.Handler.ServeHTTP(response, req)
		var challenge wire.POWChallenge
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &challenge) != nil || challenge.Bits != bits {
			t.Fatal("public PoW challenge did not honor its purpose or legacy fallback")
		}
	}
	f.update(func(settings *config.Settings) { settings.Registration = wire.RegistrationOpen })
	phaseRequest(admin, abusePagePath, url.Values{"action": {"block-domain"}, "domain": {"BLOCKED.EXAMPLE"}}, http.StatusSeeOther)
	rejected := newBrowser(f)
	proof := obtainProof(t, f, wire.POWRegister)
	denied := phaseRequest(rejected, "/register", url.Values{"username": {"blocked-mail-user"}, "email": {"unknown@Blocked.Example"},
		"password": {syntheticPass}, "pow-id": {proof.ID}, "pow-nonce": {proof.Nonce}}, http.StatusBadRequest)
	if !strings.Contains(denied.body, "请更换邮箱地址") || f.mail.last("unknown@blocked.example", "verify") != "" {
		t.Fatal("blocked domain did not produce its safe registered-email suggestion")
	}
	var count int
	if err := f.db.QueryRow("SELECT COUNT(*) FROM accounts WHERE username='blocked-mail-user'").Scan(&count); err != nil || count != 0 {
		t.Fatal("an account with a blocked domain was created")
	}
}

func TestReportsRequireAnOwnedVisitAndShareDurableQuota(t *testing.T) {
	f := newFixture(t, false)
	f.now.Store(time.Now().UTC().Unix())
	admin := phaseBrowser(f, phaseAccount(t, f, "report-admin", "admin"))
	phaseAccount(t, f, "report-viewer", "user")
	viewer := f.device()
	local := f.logIn(viewer, "report-viewer")
	host, remote := sessionDevice(f, "report-host")
	third, _ := sessionDevice(f, "report-foreign")
	sibling := f.device()
	siblingLogin := f.logIn(sibling, "report-host")
	platformRelay(t, f, "rreport")
	report := hostReport()
	report.Relay = &wire.RelayPresence{Node: "rreport", Online: true}
	publishPresence(t, host, report)
	offer := signed[wire.SessionOffer](t, viewer, http.MethodPost, "/sessions", wire.CreateSessionRequest{Target: remote.Device.NID}, http.StatusOK)
	request := wire.ReportRequest{TargetNID: &local.Device.NID, Reason: "harassment", Note: "合成举报正文保密检查"}
	foreign := fail(t, third, http.MethodPost, "/reports", wire.ReportRequest{Session: offer.Session, Reason: "other"}, wire.CodeNotFound)
	wrongDevice := fail(t, sibling, http.MethodPost, "/reports", request, wire.CodeNotFound)
	if !reflect.DeepEqual(foreign, wrongDevice) {
		t.Fatal("report authorization response revealed how the target was found")
	}
	submit := func(client *testclient.Client, request wire.ReportRequest) wire.ReportResponse {
		t.Helper()
		return signed[wire.ReportResponse](t, client, http.MethodPost, "/reports", request, http.StatusOK)
	}
	first := submit(host, request)
	if !wire.ValidUUID(first.ID) {
		t.Fatal("device did not receive its report UUID")
	}
	var ciphertext []byte
	if err := f.db.QueryRow("SELECT note FROM reports WHERE id=?", first.ID).Scan(&ciphertext); err != nil ||
		len(ciphertext) <= len(request.Note) || bytes.Contains(ciphertext, []byte(request.Note)) {
		t.Fatal("explanation was not encrypted in the report row")
	}
	admin.get("/admin/settings", http.StatusForbidden)
	admin.get(abusePagePath+"?report="+url.QueryEscape(first.ID), http.StatusOK)
	if !strings.Contains(admin.get(abusePagePath+"?report="+url.QueryEscape(first.ID), http.StatusOK).body, request.Note) {
		t.Fatal("authorized report review did not retrieve the saved explanation")
	}
	phaseRequest(admin, abusePagePath, url.Values{"action": {"resolve-report"}, "id": {first.ID},
		"disposition": {"ignored"}}, http.StatusSeeOther)
	var status string
	if err := f.db.QueryRow("SELECT status FROM reports WHERE id=?", first.ID).Scan(&status); err != nil || status != "ignored" {
		t.Fatal("operator report disposition was not saved")
	}
	request.TargetNID, request.Session = nil, offer.Session
	for range 9 {
		submit(host, request)
	}
	if retry := fail(t, host, http.MethodPost, "/reports", request, wire.CodeRateLimited); retry.Error.RetryAfter != 86400 {
		t.Fatal("report quota was not enforced by account in its rolling day")
	}
	publishPresence(t, sibling, report)
	siblingOffer := signed[wire.SessionOffer](t, viewer, http.MethodPost, "/sessions",
		wire.CreateSessionRequest{Target: siblingLogin.Device.NID}, http.StatusOK)
	fail(t, sibling, http.MethodPost, "/reports",
		wire.ReportRequest{Session: siblingOffer.Session, Reason: "other"}, wire.CodeRateLimited)
	var count int
	if err := f.db.QueryRow("SELECT COUNT(*) FROM report_usage WHERE account_id=?", remote.Account.ID).Scan(&count); err != nil || count != 10 {
		t.Fatal("accepted-report count was not persisted")
	}
	var auditPrivate int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM audit WHERE action LIKE 'abuse.report.%'
		AND (instr(detail_json,?)>0 OR target=? OR actor_id=?)`, request.Note, offer.Session, local.Device.UUID).
		Scan(&auditPrivate); err != nil || auditPrivate != 0 {
		t.Fatal("reporting audit stored details about the counterparty or explanation")
	}
	auditQuery := url.Values{"q": {"abuse.report.submit"}, "account": {remote.Account.ID},
		"device": {host.Device.UUID}, "ip": {"127.0.0.1"}}
	auditView := admin.get("/admin/audit?"+auditQuery.Encode(), http.StatusOK)
	if !strings.Contains(auditView.body, "abuse.report.submit") || strings.Contains(auditView.body, request.Note) {
		t.Fatal("audit filters did not locate the signed submission without revealing its explanation")
	}
	f.assertLogSafe(request.Note, offer.Session)
	actor := auth.Actor{AccountID: remote.Account.ID, DeviceUUID: host.Device.UUID}
	f.now.Add(86400)
	afterWindow, err := f.service.Abuse.SubmitReport(t.Context(), actor, request)
	if err != nil {
		t.Fatal("rolling-day report quota did not reopen", err)
	}
	admin.login("report-admin", syntheticPass, "")
	phaseRequest(admin, abusePagePath, url.Values{"action": {"resolve-report"}, "id": {afterWindow.ID},
		"disposition": {"ban-device"}}, http.StatusSeeOther)
	if err := f.db.QueryRow("SELECT status FROM reports WHERE id=?", afterWindow.ID).Scan(&status); err != nil || status != "handled" {
		t.Fatal("report ban did not consume the queue entry")
	}
	fail(t, viewer, http.MethodGet, "/devices", nil, wire.CodeDeviceRevoked)
}
