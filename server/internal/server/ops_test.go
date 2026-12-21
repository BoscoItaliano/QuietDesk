package server

import (
	"crypto/sha256"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/events"
	"quietdesk/server/internal/httpx"
	"quietdesk/server/internal/lines"
	"quietdesk/server/internal/retention"
	"quietdesk/server/internal/secret"
	"quietdesk/server/internal/testheadscale"
)

func TestMetricsRejectsForwardedLoopbackAndUsesPatternLabels(t *testing.T) {
	f := newFixture(t, false)
	token := "loopback-test-metrics-token-placeholder"
	hash := sha256.Sum256([]byte(token))
	f.service.options.MetricsTokenDigest = hash[:]
	f.service.options.RequestMetrics = &httpx.RequestMetrics{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /fixture/{id}", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "fixture", http.StatusBadRequest)
	})
	handler := httpx.MeasuredHandler(mux, httpx.ProxyPolicy{}, slog.New(slog.NewJSONHandler(f.logs, nil)), f.service.options.RequestMetrics)
	f.service.mountMetrics(mux)
	scrape := func(path, remote, forwarded, bearer string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = remote
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		req.Header.Set("X-Forwarded-For", forwarded)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	if result := scrape("/metrics", "198.51.100.21:50200", "127.0.0.1", ""); result.Code != http.StatusForbidden {
		t.Fatalf("external request with forged loopback status = %d", result.Code)
	}
	if result := scrape("/metrics", "127.0.0.1:50200", "", ""); result.Code != http.StatusOK {
		t.Fatalf("direct loopback status = %d", result.Code)
	}
	mux = http.NewServeMux()
	mux.HandleFunc("GET /fixture/{id}", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "fixture", http.StatusBadRequest)
	})
	f.service.options.Proxy.Enabled = true
	f.service.mountMetrics(mux)
	handler = httpx.MeasuredHandler(mux, f.service.options.Proxy, slog.New(slog.NewJSONHandler(f.logs, nil)), f.service.options.RequestMetrics)
	if result := scrape("/metrics", "127.0.0.1:50200", "", ""); result.Code != http.StatusForbidden {
		t.Fatalf("reverse proxy request without forwarding status = %d", result.Code)
	}
	scrape("/fixture/private-account-query?contains=private-query", "198.51.100.21:50200", "", "")
	account := f.create("metrics-owner")
	client := f.device()
	device := f.logIn(client, account.Username)
	signed[wire.PresenceResponse](t, client, http.MethodPost, "/presence", wire.PresenceRequest{
		AppVersion: "0.8.0", Caps: []string{"viewer"},
	}, http.StatusOK)
	poll := startPoll(t, client, currentCursor(t, client), 5)
	waitForPolls(t, f.service.EventStream, 1)
	response := scrape("/metrics", "127.0.0.1:50200", "198.51.100.21", token)
	publish(t, f, events.Notification{AccountID: account.ID, DeviceUUID: device.Device.UUID, Type: wire.EventPolicyChanged})
	receivePoll(t, poll, time.Second).Body.Close()
	if response.Code != http.StatusOK || !strings.Contains(response.Header().Get("Content-Type"), "version=0.0.4") {
		t.Fatalf("configured token did not return Prometheus text, status %d", response.Code)
	}
	body := response.Body.String()
	for _, unwanted := range []string{"private-account-query", "private-query", token, "198.51.100.21"} {
		if strings.Contains(body, unwanted) || strings.Contains(f.logs.output(), token) {
			t.Fatal("request identifiers or token escaped to metrics")
		}
	}
	for _, required := range []string{
		`qd_http_requests_total{route="GET /fixture/{id}",status="400"} 1`,
		`qd_http_errors_total{route="GET /fixture/{id}",status="400"} 1`,
		"qd_devices_online 1", "qd_event_long_polls 1", "qd_sessions_active 0", "qd_headscale_grants_active 0",
		"# TYPE qd_headscale_instance_healthy gauge", "# TYPE qd_relay_node_healthy gauge", "qd_headscale_policy_writes_total 0",
		"qd_headscale_policy_write_seconds_total 0",
	} {
		if !strings.Contains(body, required) {
			t.Errorf("missing metric %s", required)
		}
	}
	linePattern := regexp.MustCompile(`^([a-zA-Z_][a-zA-Z_0-9]*)(\{([a-zA-Z_]+="([^"\\]|\\.)*",?)+\})? [0-9]+(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)
	for _, line := range strings.Split(strings.TrimSpace(body), "\n") {
		if !strings.HasPrefix(line, "# TYPE ") && !linePattern.MatchString(line) {
			t.Fatalf("invalid metric sample %q", line)
		}
	}
}

func TestRetentionPreservesRecentCredentialsAndTheEventWatermark(t *testing.T) {
	f := newFixture(t, false)
	a := f.create("retention-owner")
	client := f.device()
	device := f.logIn(client, a.Username)
	now := f.clock()
	f.update(func(s *config.Settings) {
		s.AuditDays, s.EventHours, s.TokenHours = 2, 2, 3
	})
	expired := now.Add(-4 * time.Hour).Unix()
	opsWrite(t, f, "INSERT INTO events(account_id,type,data_json,created_at) VALUES(?,'lines.changed','{}',?)", a.ID, expired)
	var staleSeq int64
	if err := f.db.QueryRowContext(t.Context(), "SELECT MAX(seq) FROM events").Scan(&staleSeq); err != nil {
		t.Fatal(err)
	}
	opsWrite(t, f, "INSERT INTO events(account_id,type,data_json,created_at) VALUES(?,'lines.changed','{}',?)", a.ID, now.Unix())
	opsWrite(t, f, "INSERT INTO web_links(token_hash,account_id,expires_at,used_at) VALUES(X'12',?,?,?)",
		a.ID, now.Add(time.Hour).Unix(), expired)
	opsWrite(t, f, "INSERT INTO web_links(token_hash,account_id,expires_at) VALUES(X'13',?,?)", a.ID, now.Add(time.Hour).Unix())
	opsWrite(t, f, `INSERT INTO device_approvals(id,account_id,auth_generation,device_uuid,device_json,sign_pub,poll_token_hash,ip,created_at,expires_at)
		VALUES('old-approval',?,0,?,'{}',X'01',X'14','192.0.2.7',?,?)`, a.ID, device.Device.UUID, expired-120, expired)
	opsWrite(t, f, "INSERT INTO report_usage(account_id,at) VALUES(?,?),(?,?)", a.ID, now.Add(-25*time.Hour).Unix(), a.ID, expired)
	expiredDigest := sha256.Sum256([]byte("expired nonce fixture"))
	liveDigest := sha256.Sum256([]byte("live nonce fixture"))
	opsWrite(t, f, "INSERT INTO request_nonces VALUES(?,?),(?,?)", expiredDigest[:], now.UnixNano(),
		liveDigest[:], now.Add(time.Nanosecond).UnixNano())
	opsWrite(t, f, "INSERT INTO audit(at,actor_kind,actor_id,action,target,ip,detail_json) VALUES(?,'service','','test','','','{}')",
		now.Add(-72*time.Hour).Unix())
	org := organizationCreate(t, client, "Retention fixture")
	machine := organizationBind(t, f, client)
	organizationWrite(t, client, organizationCommand(t, "assign-machine", org, machine))
	oldSample := now.Add(-30 * 24 * time.Hour).Unix()
	opsWrite(t, f, `INSERT INTO organization_machine_health
		(machine_id,organization_id,epoch,enabled_after_audit_id,received_at,collected_at,inventory,inventory_hash,disk_free)
		VALUES(?,?,'synthetic',0,?,?,'{"platform":"darwin"}','snapshot',40)`, machine, org, oldSample, oldSample)
	if err := retention.Sweep(t.Context(), f.db, now); err != nil {
		t.Fatal(err)
	}
	status, err := retention.Last(t.Context(), f.db)
	if err != nil || len(status) != 5 || status[0].Removed != 2 || status[2].Removed != 1 ||
		status[3].Kind != "machine-health" || status[3].Removed != 1 || status[4].Removed != 3 {
		t.Fatalf("unexpected retention counts %v: %v", status, err)
	}
	var healthCleared bool
	if err := f.db.QueryRow(`SELECT epoch='synthetic' AND collected_at=0 AND received_at=0
		AND inventory='' AND inventory_hash='' AND disk_free IS NULL FROM organization_machine_health
		WHERE machine_id=?`, machine).Scan(&healthCleared); err != nil || !healthCleared {
		t.Fatalf("retention must clear old snapshots while preserving consent: %v", err)
	}
	cursor := staleSeq - 1
	reply, err := f.service.EventStream.Poll(t.Context(), a.ID, device.Device.UUID, &cursor, 0)
	if err != nil || !reply.Reset || reply.Cursor <= staleSeq {
		t.Fatalf("pruning weakened event resync, reset=%t cursor=%d err=%v", reply.Reset, reply.Cursor, err)
	}
	var active int
	if err := f.db.QueryRowContext(t.Context(), `SELECT
		(SELECT count(*) FROM web_links WHERE token_hash=X'13')+
		(SELECT count(*) FROM report_usage WHERE account_id=?)+
		(SELECT count(*) FROM request_nonces WHERE digest=?)`, a.ID, liveDigest[:]).Scan(&active); err != nil || active != 3 {
		t.Fatal("retention removed unexpired credential")
	}
}

func TestDeleteAccountClearsCiphertextAndMigratingTopology(t *testing.T) {
	f := newFixture(t, false)
	owner, other := f.create("ops-delete-owner"), f.create("ops-delete-other")
	v := f.logIn(f.device(), owner.Username).Device
	h := f.logIn(f.device(), other.Username).Device
	testNetwork := func() lines.Instance {
		t.Helper()
		upstream := testheadscale.New()
		t.Cleanup(upstream.Close)
		item, err := f.service.Lines.UpsertInstance(t.Context(), lines.InstanceConfig{APIKey: testheadscale.APIKey,
			Instance: lines.Instance{Name: "isolated", ControlURL: upstream.URL, Enabled: true, MaxAccounts: 10, MaxNodes: 10}}, false)
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	source, target := testNetwork(), testNetwork()
	now := f.now.Load()
	opsWrite(t, f, "UPDATE accounts SET email='ops-delete@example.test',totp_secret=? WHERE id=?",
		f.ring.Cipher.Seal([]byte("fixture"), []byte("QuietDesk TOTP "+owner.ID)), owner.ID)
	opsWrite(t, f, "INSERT INTO email_codes(id,email,purpose,expires_at,code_hash) VALUES('code','ops-delete@example.test','reset',?,?)",
		now+200, f.ring.Cipher.Seal([]byte("fixture"), []byte("QuietDesk email code reset code")))
	opsWrite(t, f, `INSERT INTO account_lines(id,account_id,kind,name,control_url,enrollment,secret)
		VALUES('fixture-line',?,'headscale','Private','https://personal.example.test','managed',?)`,
		owner.ID, f.ring.Cipher.Seal([]byte("fixture"), []byte("personal-line:"+owner.ID+":fixture-line")))
	opsWrite(t, f, `INSERT INTO account_relay_configs(id,account_id,name,address,access_key)
		VALUES('fixture-relay',?,'Private','tls://relay.example.test:7443',?)`,
		owner.ID, f.ring.Cipher.Seal([]byte("fixture"), []byte("account-relay:"+owner.ID+":fixture-relay")))
	opsWrite(t, f, `INSERT INTO reports(id,reporter_account,reporter_device,target_account,target_device,target_nid,session_id,reason,created_at,note)
		VALUES('delete-note',?,?,?,?,?,'retained-session','other',?,?)`, other.ID, h.UUID, owner.ID, v.UUID, v.NID, now,
		f.ring.Cipher.Seal([]byte("fixture"), secret.AbuseReportAAD("delete-note")))
	opsWrite(t, f, `INSERT INTO relay_usage_issues(uid,node,account,device,target,target_account,issued_day)
		VALUES('holder-receipt','node',?,?,?, ?,0),('peer-receipt','node',?,?,?, ?,0)`,
		owner.ID, v.UUID, h.UUID, other.ID, other.ID, h.UUID, v.UUID, owner.ID)
	opsWrite(t, f, "INSERT INTO relay_usage_daily VALUES('node',?,0,13,0,1)", owner.ID)
	opsWrite(t, f, "INSERT INTO account_hs(account_id,instance_id,hs_user_id,hs_user_name) VALUES(?,?,'2','qd-aa')", owner.ID, target.ID)
	opsWrite(t, f, `INSERT INTO hs_migrations(account_id,source_id,target_id,source_user_id,target_user_id,user_name,started_at,deadline,active)
		VALUES(?,?,?,'1','2','qd-aa',?,?,1)`, owner.ID, source.ID, target.ID, now, now+200)
	opsWrite(t, f, `INSERT INTO sessions(id,viewer_device,viewer_account,viewer_nid,viewer_epoch,host_device,host_account,host_nid,host_epoch,state,created_at,expires_at)
		SELECT 'retained-session',v.uuid,v.account_id,v.nid,v.presence_epoch,h.uuid,h.account_id,h.nid,h.presence_epoch,'active',?,? FROM devices v,devices h
		WHERE v.uuid=? AND h.uuid=?`, now, now+120, v.UUID, h.UUID)
	opsWrite(t, f, "INSERT INTO hs_grants VALUES('retained-session',?,'100.64.0.1','100.64.0.2',5908,?)", target.ID, now+120)
	opsWrite(t, f, "INSERT INTO session_attempts VALUES(?,?,? ,?,?)", owner.ID, v.UUID, "192.0.2.7", h.NID, now)
	if err := f.service.Accounts.Delete(t.Context(), owner.ID, "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	var credentials, queued, hostNID int
	var terminal string
	if err := f.db.QueryRowContext(t.Context(), `SELECT (
		(SELECT count(*) FROM accounts WHERE id=?1)+(SELECT count(*) FROM email_codes WHERE email='ops-delete@example.test')+
		(SELECT count(*) FROM account_lines WHERE account_id=?1)+(SELECT count(*) FROM account_relay_configs WHERE account_id=?1)+
		(SELECT count(*) FROM reports WHERE reporter_account=?1 OR target_account=?1)+
		(SELECT count(*) FROM relay_usage_issues WHERE account=?1 OR target_account=?1)+
		(SELECT count(*) FROM relay_usage_daily WHERE account=?1)+
		(SELECT count(*) FROM hs_grants WHERE id='retained-session')+(SELECT count(*) FROM devices WHERE account_id=?1)),
		(SELECT count(*) FROM hs_cleanup WHERE account_id=?1 AND hostname=''),
		(SELECT host_nid FROM sessions WHERE id='retained-session'),
		(SELECT state FROM sessions WHERE id='retained-session')`, owner.ID).Scan(&credentials, &queued, &hostNID, &terminal); err != nil {
		t.Fatal(err)
	}
	if credentials != 0 || queued != 2 || terminal != "ended" || hostNID != h.NID {
		t.Fatalf("deletion residual %d, cleanup %d, history state %s and device %d", credentials, queued, terminal, hostNID)
	}
	var limitHistory int
	if err := f.db.QueryRowContext(t.Context(), "SELECT count(*) FROM session_attempts WHERE viewer_account='' AND viewer_device=?", v.UUID).Scan(&limitHistory); err != nil || limitHistory != 1 {
		t.Fatal("account deletion reset an active device rate window or retained the account ID")
	}
	var retainedReceipts, aggregate int
	if err := f.db.QueryRowContext(t.Context(), `SELECT (SELECT count(*) FROM relay_usage_issues WHERE
		(uid='holder-receipt' AND account='' AND device='' AND target='') OR (uid='peer-receipt' AND account=? AND target='')),
		(SELECT tcp FROM relay_usage_daily WHERE account='' AND node='node' AND day=0)`, other.ID).
		Scan(&retainedReceipts, &aggregate); err != nil || retainedReceipts != 2 || aggregate != 13 {
		t.Fatalf("deletion did not preserve anonymous receipts and node aggregate: %d %d %v", retainedReceipts, aggregate, err)
	}
}

func TestOpsConsoleProtectsDrainAndRetentionActions(t *testing.T) {
	f := newFixture(t, false)
	f.now.Store(time.Now().Unix())
	root := phaseBrowser(f, phaseAccount(t, f, "ops-superuser", "superadmin"))
	admin := phaseBrowser(f, phaseAccount(t, f, "ops-limited", "admin"))
	owner := f.create("ops-network-owner")
	client := f.device()
	f.logIn(client, owner.Username)
	upstream := testheadscale.New()
	t.Cleanup(upstream.Close)
	net, err := f.service.Lines.UpsertInstance(t.Context(), lines.InstanceConfig{APIKey: testheadscale.APIKey,
		Instance: lines.Instance{Name: "Fixture", ControlURL: upstream.URL, Enabled: true, MaxAccounts: 1, MaxNodes: 10}}, false)
	if err != nil {
		t.Fatal(err)
	}
	signed[wire.LineEnrollResponse](t, client, http.MethodPost, "/lines/platform/enroll", wire.EmptyRequest{}, http.StatusOK)
	if !strings.Contains(root.get("/admin", http.StatusOK).body, "容量已达 80%") {
		t.Fatal("actual assigned capacity was not visible in the console")
	}
	action := url.Values{"action": {"drain"}, "id": {net.ID}}
	admin.post("/admin/networks", action, http.StatusForbidden)
	root.post("/admin/networks", action, http.StatusForbidden)
	page := phaseRequest(root, "/admin/networks", action, http.StatusOK)
	if !strings.Contains(page.body, "已分配的账号仍可使用此实例") || !strings.Contains(page.body, "仅限已分配账号") ||
		!strings.Contains(page.body, `value="disable" data-confirm=`) {
		t.Fatal("drain did not distinguish existing access from disabling the instance")
	}
	signed[wire.LineEnrollResponse](t, client, http.MethodPost, "/lines/platform/enroll", wire.EmptyRequest{}, http.StatusOK)

	disable := url.Values{"action": {"disable"}, "id": {net.ID}}
	admin.post("/admin/networks", disable, http.StatusForbidden)
	root.post("/admin/networks", disable, http.StatusForbidden)
	upstream.FailWrites(1)
	page = phaseRequest(root, "/admin/networks", disable, http.StatusOK)
	if strings.Contains(page.body, "实例已停用") || !strings.Contains(page.body, "仅限已分配账号") {
		t.Fatal("unsuccessful policy update was presented as a completed disable")
	}
	page = phaseRequest(root, "/admin/networks", disable, http.StatusOK)
	if !strings.Contains(page.body, "实例已停用") || !strings.Contains(page.body, `value="enable"`) ||
		strings.Contains(page.body, `value="resume"`) || !strings.Contains(page.body, "1 / 1 账号") {
		t.Fatal("disabled instance did not retain its assignment or offered the wrong action")
	}
	fail(t, client, http.MethodPost, "/lines/platform/enroll", wire.EmptyRequest{}, wire.CodeLineUnavailable)
	enable := url.Values{"action": {"enable"}, "id": {net.ID}}
	page = phaseRequest(root, "/admin/networks", enable, http.StatusOK)
	if !strings.Contains(page.body, "实例已启用，仅限已分配的账号使用") || !strings.Contains(page.body, `value="resume"`) {
		t.Fatal("re-enabling an instance lost its drain setting")
	}
	signed[wire.LineEnrollResponse](t, client, http.MethodPost, "/lines/platform/enroll", wire.EmptyRequest{}, http.StatusOK)

	change := url.Values{"action": {"retention"}, "sessionDays": {"10"}, "eventHours": {"12"}, "tokenHours": {"8"}}
	admin.post("/admin/settings", change, http.StatusForbidden)
	root.post("/admin/settings", change, http.StatusForbidden)
	phaseRequest(root, "/admin/settings", change, http.StatusOK)
	stored, err := config.Read(t.Context(), f.db)
	if err != nil || stored.SessionDays != 10 || stored.EventHours != 12 || stored.TokenHours != 8 || stored.AuditDays != 90 {
		t.Fatalf("retention form did not save the requested values: %v", err)
	}
}

func opsWrite(t *testing.T, f *fixture, query string, args ...any) {
	t.Helper()
	if _, err := f.db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func TestAccountSessionRetentionAndDeletion(t *testing.T) {
	f := newFixture(t, false)
	a := f.create("retention-user")
	f.update(func(s *config.Settings) { s.SessionDays = 7 })
	now := f.clock()
	cutoff := now.AddDate(0, 0, -7).Unix()
	for _, end := range []int64{cutoff, cutoff + 1} {
		opsWrite(t, f, `INSERT INTO account_sessions(account_id,viewer_device,host_device,route,result,started_at,ended_at,viewer_started_at,received_at)
 VALUES(?,'v','h','lan','ok',?,?,?,?)`, a.ID, end-1, end, end-1, end)
	}
	opsWrite(t, f, `INSERT INTO sessions(id,viewer_device,viewer_account,viewer_nid,viewer_epoch,host_device,host_account,host_nid,host_epoch,state,result,created_at,ended_at,expires_at)
 VALUES('id','v',?,234567891,1,'h','other',123456789,1,'ended','ok',1,2,3)`, a.ID)
	if err := retention.Sweep(t.Context(), f.db, now); err != nil {
		t.Fatal(err)
	}
	assertScalar(t, f, "SELECT removed FROM ops_retention_status WHERE kind='sessions'", 2)
	assertScalar(t, f, "SELECT count(*) FROM account_sessions", 1)
	opsWrite(t, f, "DELETE FROM accounts WHERE id=?", a.ID)
	assertScalar(t, f, "SELECT count(*) FROM account_sessions", 0)
}
