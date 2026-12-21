package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/events"
	"quietdesk/server/internal/presence"
	"quietdesk/server/internal/relay"
	"quietdesk/server/internal/store"
	"quietdesk/server/internal/testclient"
)

func eventPath(cursor int64, wait int) string {
	return fmt.Sprintf("/events?cursor=%d&wait=%d", cursor, wait)
}

func currentCursor(t *testing.T, device *testclient.Client) int64 {
	t.Helper()
	response := signed[wire.EventsResponse](t, device, http.MethodGet, "/events?wait=25", nil, http.StatusOK)
	if response.Reset || response.Events == nil || len(response.Events) != 0 {
		t.Fatal("initial cursor query did not return an explicit empty event list")
	}
	return response.Cursor
}

func publish(t *testing.T, f *fixture, notice events.Notification) {
	t.Helper()
	if err := store.Transaction(t.Context(), f.db, func(tx *sql.Tx) error {
		return f.service.Events.Publish(t.Context(), tx, notice)
	}); err != nil {
		t.Fatal(err)
	}
}

func waitForPolls(t *testing.T, stream *events.Stream, total int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for stream.Waiting() != total {
		if time.Now().After(deadline) {
			t.Fatalf("waiting polls = %d, want %d", stream.Waiting(), total)
		}
		time.Sleep(time.Millisecond)
	}
}

type receivedPoll struct {
	response *http.Response
	err      error
}

func startPoll(t *testing.T, client *testclient.Client, cursor int64, wait int) <-chan receivedPoll {
	t.Helper()
	done := make(chan receivedPoll, 1)
	go func() {
		response, err := client.Do(t.Context(), http.MethodGet, wire.APIPrefix+eventPath(cursor, wait), nil)
		done <- receivedPoll{response, err}
	}()
	return done
}

func receivePoll(t *testing.T, done <-chan receivedPoll, maximum time.Duration) *http.Response {
	t.Helper()
	select {
	case result := <-done:
		if result.err != nil {
			t.Fatal(result.err)
		}
		return result.response
	case <-time.After(maximum):
		t.Fatal("long poll did not return by its deadline")
		return nil
	}
}

func TestPresenceDirectoryAndRevisionFollowOnlineTransitions(t *testing.T) {
	f := newFixture(t, false)
	if _, _, err := f.service.Relay.Register(t.Context(), relay.Node{ID: "r1", Name: "Fixture", Address: "tls://127.0.0.1:7443", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	account := f.create("presence-owner")
	outsideAccount := f.create("presence-outside")
	viewer, host, outsider := f.device(), f.device(), f.device()
	f.logIn(viewer, "presence-owner")
	f.logIn(host, "presence-owner")
	f.logIn(outsider, "presence-outside")
	const assignedInstance = "directory-fixture"
	if _, err := f.db.Exec(`INSERT INTO hs_instances(id,name,control_url,api_key,max_accounts,max_nodes)
		VALUES (?,'Directory fixture','https://directory.example.test',X'00',8,8)`, assignedInstance); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO account_hs(account_id,instance_id,hs_user_id,hs_user_name)
		VALUES (?,?,'1','qd-directory-fixture')`, account.ID, assignedInstance); err != nil {
		t.Fatal(err)
	}
	insertNode := func(line, ip string, verified bool) {
		t.Helper()
		_, err := f.db.Exec(`INSERT INTO device_nodes(device_uuid,line_id,ip,hostname,verified,updated_at,account_id,hs_instance_id)
			VALUES(?,?,?,?,?,?,?,?)`, host.Device.UUID, line, ip, "fixture", verified, f.clock().Unix(), account.ID, assignedInstance)
		if err != nil {
			t.Fatal(err)
		}
	}
	// Pending and stale reports do not become verified directory addresses.
	insertNode("platform", "100.64.0.19", true)
	insertNode("ln_ab12cd34ef56", "100.64.0.20", false)
	initial := signed[wire.DirectoryResponse](t, viewer, http.MethodGet, "/devices", nil, http.StatusOK)
	cursor := currentCursor(t, viewer)
	payload := wire.PresenceRequest{
		Sharing: true, Port: 5908, UDP: true, AccountDirect: true, LAN: []string{"192.168.20.5"}, AppVersion: "0.8.0",
		Caps: []string{"host", "viewer"}, Lines: []wire.PresenceLine{{Line: "platform", IP: "100.64.0.20", State: "running"}},
		Relay: &wire.RelayPresence{Node: "r1", Online: true}, IDConnect: &wire.IDConnectPresence{Accept: true, Confirm: true},
		PublicDirect: &wire.PublicDirectEndpoint{IP: "2001:4860:0000::1", Port: 15908},
	}
	first := signed[wire.PresenceResponse](t, host, http.MethodPost, "/presence", payload, http.StatusOK)
	if !first.OK || first.Rev != initial.Rev+1 || first.Interval != 30 {
		t.Fatalf("first presence revision = %+v, initial %d", first, initial.Rev)
	}
	response := signed[wire.EventsResponse](t, viewer, http.MethodGet, eventPath(cursor, 25), nil, http.StatusOK)
	assertDirectoryEvent(t, response, first.Rev)
	cursor = response.Cursor
	dir := signed[wire.DirectoryResponse](t, viewer, http.MethodGet, "/devices", nil, http.StatusOK)
	remote := directoryMember(t, dir, host.Device.UUID)
	if remote.PublicDirect == nil || *remote.PublicDirect != (wire.PublicDirectEndpoint{IP: "2001:4860::1", Port: 15908}) {
		t.Fatalf("missing or noncanonical public endpoint: %+v", remote.PublicDirect)
	}
	if len(dir.Devices) != 2 || !remote.Online || remote.Sharing == nil || !*remote.Sharing || remote.Port != 5908 ||
		len(remote.LAN) != 1 || remote.LAN[0] != "192.168.20.5" || len(remote.Lines) != 1 ||
		remote.Lines[0].IP != "100.64.0.19" || remote.Relay == nil || !remote.Relay.Online || remote.IDConnect == nil || !remote.IDConnect.Accept {
		t.Fatalf("online directory response = %+v", remote)
	}
	setLineOwner := func(accountID, instanceID string) {
		t.Helper()
		if _, err := f.db.Exec(`UPDATE device_nodes SET account_id=?,hs_instance_id=?
			WHERE device_uuid=? AND line_id='platform'`, accountID, instanceID, host.Device.UUID); err != nil {
			t.Fatal(err)
		}
	}
	for _, stale := range [][2]string{{outsideAccount.ID, assignedInstance}, {account.ID, "old-instance"}} {
		setLineOwner(stale[0], stale[1])
		reply := signed[wire.DirectoryResponse](t, viewer, http.MethodGet, "/devices", nil, http.StatusOK)
		if member := directoryMember(t, reply, host.Device.UUID); !member.Online || len(member.Lines) != 0 {
			t.Fatal("directory exposed an address verified for a different owner or instance")
		}
	}
	setLineOwner(account.ID, assignedInstance)
	foreign := signed[wire.DirectoryResponse](t, outsider, http.MethodGet, "/devices", nil, http.StatusOK)
	if len(foreign.Devices) != 1 || foreign.Devices[0].UUID != outsider.Device.UUID || len(foreign.Devices[0].LAN) != 0 || foreign.Devices[0].PublicDirect != nil {
		t.Fatal("another account could see presence data")
	}

	f.now.Add(5)
	invalid := payload
	invalid.LAN = []string{"224.0.0.1"}
	fail(t, host, http.MethodPost, "/presence", invalid, wire.CodeBadRequest)
	invalid = payload
	for _, ip := range []string{"localhost", "127.0.0.1", "192.168.1.4", "100.64.0.1", "169.254.169.254", "::ffff:127.0.0.1"} {
		invalid.PublicDirect = &wire.PublicDirectEndpoint{IP: ip, Port: 15908}
		fail(t, host, http.MethodPost, "/presence", invalid, wire.CodeBadRequest)
	}
	stable := signed[wire.PresenceResponse](t, host, http.MethodPost, "/presence", payload, http.StatusOK)
	if stable.Rev != first.Rev {
		t.Fatal("identical heartbeat bumped availability revision")
	}
	payload.UDP = false
	moved := signed[wire.PresenceResponse](t, host, http.MethodPost, "/presence", payload, http.StatusOK)
	response = signed[wire.EventsResponse](t, viewer, http.MethodGet, eventPath(cursor, 0), nil, http.StatusOK)
	assertDirectoryEvent(t, response, moved.Rev)
	if moved.Rev != stable.Rev+1 {
		t.Fatal("changed report did not advance the revision")
	}
	cursor = response.Cursor
	payload.PublicDirect = nil
	moved = signed[wire.PresenceResponse](t, host, http.MethodPost, "/presence", payload, http.StatusOK)
	response = signed[wire.EventsResponse](t, viewer, http.MethodGet, eventPath(cursor, 0), nil, http.StatusOK)
	assertDirectoryEvent(t, response, moved.Rev)
	cursor = response.Cursor
	dir = signed[wire.DirectoryResponse](t, viewer, http.MethodGet, "/devices", nil, http.StatusOK)
	if directoryMember(t, dir, host.Device.UUID).PublicDirect != nil {
		t.Fatal("withdrawn public endpoint remained visible")
	}
	if err := f.service.Presence.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	var seen int64
	var source string
	if err := f.db.QueryRow(`SELECT last_seen_at,last_ip FROM devices WHERE uuid=? AND account_id=?`,
		host.Device.UUID, account.ID).Scan(&seen, &source); err != nil || seen != f.clock().Unix() || source != "127.0.0.1" {
		t.Fatalf("persisted heartbeat seen=%d ip=%q err=%v", seen, source, err)
	}
	f.now.Add(int64(presence.OnlineLifetime / time.Second))
	for range 2 {
		if err := f.service.Presence.Sweep(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	response = signed[wire.EventsResponse](t, viewer, http.MethodGet, eventPath(cursor, 0), nil, http.StatusOK)
	assertDirectoryEvent(t, response, moved.Rev+1)
	dir = signed[wire.DirectoryResponse](t, viewer, http.MethodGet, "/devices", nil, http.StatusOK)
	remote = directoryMember(t, dir, host.Device.UUID)
	if remote.Online || remote.LastSeen != seen || remote.Sharing != nil || remote.UDP != nil || remote.AccountDirect != nil ||
		len(remote.LAN) != 0 || len(remote.Lines) != 0 || remote.Relay != nil || remote.IDConnect != nil || remote.PublicDirect != nil {
		t.Fatal("offline directory exposed volatile values")
	}

	report := wire.SessionAuditRequest{Peer: host.Device.UUID, Role: "viewer", Mode: "account",
		Route: "line:platform", StartedAt: seen, EndedAt: seen + 60, Result: "ok"}
	signed[map[string]bool](t, viewer, http.MethodPost, "/audit/sessions", report, http.StatusOK)
	forwarded := report
	forwarded.Route = "line"
	fail(t, viewer, http.MethodPost, "/audit/sessions", forwarded, wire.CodeBadRequest)
	forwarded.Role = "host"
	forwarded.Peer = viewer.Device.UUID
	signed[map[string]bool](t, host, http.MethodPost, "/audit/sessions", forwarded, http.StatusOK)
	direct := report
	direct.Route = "publicDirect"
	amount := int64(9)
	direct.Traffic = &wire.SessionTraffic{Sent: 5, Received: 20, DirectSent: &amount}
	fail(t, viewer, http.MethodPost, "/audit/sessions", direct, wire.CodeBadRequest)
	direct.Traffic.DirectReceived = &amount
	signed[map[string]bool](t, viewer, http.MethodPost, "/audit/sessions", direct, http.StatusOK)

	spoofed := report
	spoofed.Peer = outsider.Device.UUID
	fail(t, viewer, http.MethodPost, "/audit/sessions", spoofed, wire.CodeNotFound)
	assertScalar(t, f, "SELECT count(*) FROM account_sessions", 1)
	var merged int
	if err := f.db.QueryRow(`SELECT count(*) FROM account_sessions WHERE viewer_device=? AND host_device=? AND route='publicDirect'
		AND viewer_started_at=? AND host_started_at=? AND result='ok' AND bytes=25 AND direct_bytes=14`, viewer.Device.UUID, host.Device.UUID, seen, seen).Scan(&merged); err != nil || merged != 1 {
		t.Fatalf("merged reports: %d, %v", merged, err)
	}
	var audits int
	if err := f.db.QueryRow(`SELECT count(*) FROM audit WHERE action='session.report' AND actor_id=? AND target=?`,
		viewer.Device.UUID, host.Device.UUID).Scan(&audits); err != nil || audits != 2 {
		t.Fatalf("session audit count %d, %v", audits, err)
	}
}

func TestDeviceReenrollmentCannotReusePreviousPresence(t *testing.T) {
	f := newFixture(t, false)
	f.create("active-owner")
	f.create("another-owner")
	owner, changing, other := f.device(), f.device(), f.device()
	f.logIn(owner, "active-owner")
	f.logIn(changing, "active-owner")
	f.logIn(other, "another-owner")
	state := wire.PresenceRequest{
		Sharing: true, Port: 5908, LAN: []string{"192.168.20.5"}, AppVersion: "0.8.0",
	}
	signed[wire.PresenceResponse](t, changing, http.MethodPost, "/presence", state, http.StatusOK)
	if err := f.service.Presence.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.logIn(changing, "another-owner")
	directory := signed[wire.DirectoryResponse](t, other, http.MethodGet, "/devices", nil, http.StatusOK)
	device := directoryMember(t, directory, changing.Device.UUID)
	if device.Online || device.LastSeen != 0 || device.Sharing != nil || len(device.LAN) != 0 {
		t.Fatal("new account inherited the old account's presence")
	}
	f.logIn(changing, "active-owner")
	directory = signed[wire.DirectoryResponse](t, owner, http.MethodGet, "/devices", nil, http.StatusOK)
	device = directoryMember(t, directory, changing.Device.UUID)
	if device.Online || device.LastSeen != 0 || device.Sharing != nil || len(device.LAN) != 0 {
		t.Fatal("re-enrollment revived a pre-revocation heartbeat")
	}
}

func directoryMember(t *testing.T, directory wire.DirectoryResponse, uuid string) wire.DirectoryDevice {
	t.Helper()
	for _, device := range directory.Devices {
		if device.UUID == uuid {
			return device
		}
	}
	t.Fatal("expected directory device missing")
	return wire.DirectoryDevice{}
}

func assertDirectoryEvent(t *testing.T, response wire.EventsResponse, rev int64) {
	t.Helper()
	var event wire.RevisionEvent
	if response.Reset || len(response.Events) != 1 || response.Events[0].Type != wire.EventDirectoryChanged ||
		json.Unmarshal(response.Events[0].Data, &event) != nil || event.Rev != rev || response.Cursor != response.Events[0].Seq {
		t.Fatalf("want one directory revision %d, got %+v", rev, response)
	}
}

func TestEventRecipientsHistoryAndPollingDeadlines(t *testing.T) {
	f := newFixture(t, false)
	account := f.create("events-owner")
	f.create("events-outsider")
	client, newcomer, outsider := f.device(), f.device(), f.device()
	f.logIn(client, "events-owner")
	f.logIn(outsider, "events-outsider")
	clientStart, outsiderStart := currentCursor(t, client), currentCursor(t, outsider)
	f.logIn(newcomer, "events-owner")
	current := currentCursor(t, newcomer)
	stream := signed[wire.EventsResponse](t, client, http.MethodGet, eventPath(clientStart, 25), nil, http.StatusOK)
	if len(stream.Events) != 2 || stream.Events[0].Type != wire.EventNewDevice || stream.Events[1].Type != wire.EventDirectoryChanged {
		t.Fatalf("existing device missed new-device notification: %+v", stream)
	}
	own := signed[wire.EventsResponse](t, newcomer, http.MethodGet, eventPath(clientStart, 0), nil, http.StatusOK)
	if len(own.Events) != 1 || own.Events[0].Type != wire.EventDirectoryChanged {
		t.Fatal("new device received a notification about its own login")
	}
	publish(t, f, events.Notification{AccountID: account.ID, DeviceUUID: client.Device.UUID, Type: wire.EventPolicyChanged})
	started := time.Now()
	empty := signed[wire.EventsResponse](t, newcomer, http.MethodGet, eventPath(current, 1), nil, http.StatusOK)
	if empty.Reset || empty.Events == nil || len(empty.Events) != 0 || time.Since(started) < 950*time.Millisecond {
		t.Fatal("a wait with no eligible event did not return an empty timeout result")
	}
	foreign := signed[wire.EventsResponse](t, outsider, http.MethodGet, eventPath(outsiderStart, 0), nil, http.StatusOK)
	if foreign.Reset || foreign.Cursor != outsiderStart || len(foreign.Events) != 0 {
		t.Fatal("another account observed cursor updates")
	}
	f.now.Add(int64((24 * time.Hour) / time.Second))
	if err := f.service.EventStream.Cleanup(t.Context()); err != nil {
		t.Fatal(err)
	}
	expired := signed[wire.EventsResponse](t, client, http.MethodGet, eventPath(current, 0), nil, http.StatusOK)
	if !expired.Reset || expired.Events != nil || expired.Cursor <= current {
		t.Fatal("an expired targeted event did not reset the recipient")
	}
	self := signed[wire.EventsResponse](t, newcomer, http.MethodGet, eventPath(current, 0), nil, http.StatusOK)
	if self.Reset || self.Cursor != current || len(self.Events) != 0 {
		t.Fatal("targeted event retention reset an unrelated device")
	}
}

func TestNativeRecordIdentityFollowsThePrivateDirectoryAndSuppressesConflicts(t *testing.T) {
	f := newFixture(t, false)
	f.create("record-match")
	f.create("record-outside")
	host, viewer, outsider := f.device(), f.device(), f.device()
	f.logIn(host, "record-match")
	f.logIn(viewer, "record-match")
	f.logIn(outsider, "record-outside")
	const nativeID = "29e6781b-11a9-407b-84c9-62db0a533de6"
	report := wire.PresenceRequest{AppVersion: "0.7.3", Caps: []string{"host", "qdax1"}, NativeDeviceID: nativeID}
	signed[wire.PresenceResponse](t, host, http.MethodPost, "/presence", report, http.StatusOK)
	dir := signed[wire.DirectoryResponse](t, viewer, http.MethodGet, "/devices", nil, http.StatusOK)
	var confirmed bool
	for _, row := range dir.Devices {
		if row.UUID == host.Device.UUID && row.NativeDeviceID == nativeID && row.UUID != nativeID {
			confirmed = true
		}
	}
	if !confirmed {
		t.Fatal("the same account did not see the host's own legacy identifier")
	}
	other := signed[wire.DirectoryResponse](t, outsider, http.MethodGet, "/devices", nil, http.StatusOK)
	for _, row := range other.Devices {
		if row.UUID == host.Device.UUID || row.NativeDeviceID == nativeID {
			t.Fatal("the private account identifier leaked to another account")
		}
	}
	report.NativeDeviceID = ""
	signed[wire.PresenceResponse](t, host, http.MethodPost, "/presence", report, http.StatusOK)
	dir = signed[wire.DirectoryResponse](t, viewer, http.MethodGet, "/devices", nil, http.StatusOK)
	for _, row := range dir.Devices {
		if row.UUID == host.Device.UUID && row.NativeDeviceID != nativeID {
			t.Fatal("a legacy presence message erased the saved identity")
		}
	}
	report.NativeDeviceID = nativeID
	signed[wire.PresenceResponse](t, viewer, http.MethodPost, "/presence", report, http.StatusOK)
	dir = signed[wire.DirectoryResponse](t, host, http.MethodGet, "/devices", nil, http.StatusOK)
	for _, row := range dir.Devices {
		if row.NativeDeviceID != "" {
			t.Fatal("the directory assigned an ambiguous record identifier")
		}
	}
	report.NativeDeviceID = viewer.Device.UUID
	signed[wire.PresenceResponse](t, host, http.MethodPost, "/presence", report, http.StatusOK)
	dir = signed[wire.DirectoryResponse](t, viewer, http.MethodGet, "/devices", nil, http.StatusOK)
	for _, row := range dir.Devices {
		if row.UUID == host.Device.UUID && row.NativeDeviceID != "" {
			t.Fatal("an alias shadowed the account identity of another device")
		}
	}
}

func TestRemovalDeliversTerminalEventAndRejectsNextSignedRequest(t *testing.T) {
	f := newFixture(t, false)
	account := f.create("revoke-owner")
	owner, removed := f.device(), f.device()
	f.logIn(owner, "revoke-owner")
	f.logIn(removed, "revoke-owner")
	cursor := currentCursor(t, removed)
	ctx := t.Context()

	result := startPoll(t, removed, cursor, 25)
	waitForPolls(t, f.service.EventStream, 1)
	// Keep the terminal event and a subsequent account notification in the same committed view.
	if err := store.Transaction(ctx, f.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE devices SET status='revoked',revoked_at=? WHERE uuid=?`, f.clock().Unix(), removed.Device.UUID); err != nil {
			return err
		}
		for _, notice := range []events.Notification{
			{AccountID: account.ID, Type: wire.EventDeviceRevoked, Data: wire.DeviceRevokedEvent{UUID: removed.Device.UUID}},
			{AccountID: account.ID, Type: wire.EventNewDevice, Data: wire.NewDeviceEvent{UUID: owner.Device.UUID, Name: "new account data"}},
		} {
			if err := f.service.Events.Publish(ctx, tx, notice); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	first := decodeResponse[wire.EventsResponse](t, receivePoll(t, result, 2*time.Second), http.StatusOK)
	if len(first.Events) != 1 || first.Events[0].Type != wire.EventDeviceRevoked {
		t.Fatalf("removed device received unexpected events: %+v", first)
	}
	fail(t, removed, http.MethodGet, "/devices", nil, wire.CodeDeviceRevoked)

	// The public deletion path must make the same transition and increment the directory revision.
	other := f.device()
	f.logIn(other, "revoke-owner")
	cursor = currentCursor(t, other)
	result = startPoll(t, other, cursor, 25)
	waitForPolls(t, f.service.EventStream, 1)
	removedReply := signed[wire.DeviceRemoveResponse](t, owner, http.MethodDelete, "/devices/"+other.Device.UUID, nil, http.StatusOK)
	reply := decodeResponse[wire.EventsResponse](t, receivePoll(t, result, 2*time.Second), http.StatusOK)
	var event wire.DeviceRevokedEvent
	if len(reply.Events) != 1 || reply.Events[0].Type != wire.EventDeviceRevoked ||
		json.Unmarshal(reply.Events[0].Data, &event) != nil || event.UUID != other.Device.UUID ||
		!removedReply.OK || removedReply.RevokedAt != f.clock().Unix() || event.At != removedReply.RevokedAt {
		t.Fatalf("device removal failed to deliver its event: %+v", reply)
	}
	fail(t, other, http.MethodGet, "/events", nil, wire.CodeDeviceRevoked)
	dir := signed[wire.DirectoryResponse](t, owner, http.MethodGet, "/devices", nil, http.StatusOK)
	if len(dir.Devices) != 1 || dir.Devices[0].UUID != owner.Device.UUID {
		t.Fatal("revoked devices remained in the directory")
	}

	result = startPoll(t, owner, currentCursor(t, owner), 25)
	waitForPolls(t, f.service.EventStream, 1)
	if err := f.service.Accounts.ChangePassword(ctx, account.ID, syntheticPass, changedPass, "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	signedOut := decodeResponse[wire.EventsResponse](t, receivePoll(t, result, 2*time.Second), http.StatusOK)
	if len(signedOut.Events) != 1 || signedOut.Events[0].Type != wire.EventAccountSignedOut {
		t.Fatalf("password change did not deliver account sign-out: %+v", signedOut)
	}
	fail(t, owner, http.MethodGet, "/events", nil, wire.CodeDeviceRevoked)
}

func TestEventPollingReleasesOnServerCancellation(t *testing.T) {
	f := newFixture(t, false)
	f.create("shutdown-owner")
	client := f.device()
	f.logIn(client, "shutdown-owner")
	cursor := currentCursor(t, client)
	lifetime, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	listener := httptest.NewUnstartedServer(f.test.Config.Handler)
	listener.Config.BaseContext = func(net.Listener) context.Context { return lifetime }
	listener.Start()
	t.Cleanup(listener.Close)
	client.BaseURL, client.HTTP = listener.URL, listener.Client()
	done := startPoll(t, client, cursor, 25)
	waitForPolls(t, f.service.EventStream, 1)
	cancel()
	shutdown, stop := context.WithTimeout(t.Context(), 2*time.Second)
	defer stop()
	if err := listener.Config.Shutdown(shutdown); err != nil {
		t.Fatal(err)
	}
	failure := decodeResponse[wire.ErrorResponse](t, receivePoll(t, done, 2*time.Second), http.StatusServiceUnavailable)
	if failure.Error.Code != wire.CodeUnavailable || f.service.EventStream.Waiting() != 0 {
		t.Fatal("shutdown left a poll blocked")
	}
}

func TestConcurrentSignedLongPollsAndPresenceReports(t *testing.T) {
	f := newFixture(t, false)
	account := f.create("concurrent-owner")
	const count = 100
	if _, err := f.db.Exec(`UPDATE accounts SET max_devices=? WHERE id=?`, count, account.ID); err != nil {
		t.Fatal(err)
	}
	devices := make([]*testclient.Client, count)
	for i := range devices {
		d := f.device()
		pub, err := d.Device.PublicKey()
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.db.Exec(`INSERT INTO devices
			(uuid,account_id,nid,name,platform,model,app_version,os_version,sign_pub,caps_json,created_at)
			VALUES(?,?,?,?,?,?,?,?,?,'[]',?)`, d.Device.UUID, account.ID, 100000000+i, d.Device.Name,
			d.Device.Platform, d.Device.Model, d.Device.AppVersion, d.Device.OSVersion, []byte(pub), f.clock().Unix())
		if err != nil {
			t.Fatal(err)
		}
		devices[i] = d
	}
	polls := make([]<-chan receivedPoll, count)
	for i, client := range devices {
		polls[i] = startPoll(t, client, 0, 15)
	}
	waitForPolls(t, f.service.EventStream, count)

	var reports sync.WaitGroup
	errs := make(chan error, count)
	for _, client := range devices {
		reports.Go(func() {
			reply, err := client.Do(t.Context(), http.MethodPost, wire.APIPrefix+"/presence",
				wire.PresenceRequest{AppVersion: "0.8.0", Caps: []string{"viewer"}})
			if err != nil {
				errs <- err
				return
			}
			defer reply.Body.Close()
			if reply.StatusCode != http.StatusOK {
				errs <- fmt.Errorf("presence response HTTP %d", reply.StatusCode)
			}
		})
	}
	reports.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	for _, poll := range polls {
		events := decodeResponse[wire.EventsResponse](t, receivePoll(t, poll, 2*time.Second), http.StatusOK)
		if events.Reset || len(events.Events) == 0 || events.Events[0].Type != wire.EventDirectoryChanged {
			t.Fatal("concurrent poll missed directory publication")
		}
	}
	dir := signed[wire.DirectoryResponse](t, devices[0], http.MethodGet, "/devices", nil, http.StatusOK)
	if dir.Rev != count || len(dir.Devices) != count || f.service.EventStream.Waiting() != 0 {
		t.Fatalf("presence concurrency result: rev %d, devices %d, waiting %d", dir.Rev, len(dir.Devices), f.service.EventStream.Waiting())
	}
}

func TestLinuxRegistrationKeepsLegacyDirectoryAndCursorUsable(t *testing.T) {
	f := newFixture(t, false)
	f.create("linux-directory")
	legacy, linux := f.device(), f.device()
	f.logIn(legacy, "linux-directory")
	cursor := currentCursor(t, legacy)
	linux.Device.Platform = wire.PlatformLinux
	f.logIn(linux, "linux-directory")

	optIn := wire.LinuxDevicesQuery + "=1"
	legacyDirectory := signed[wire.DirectoryResponse](t, legacy, http.MethodGet, "/devices", nil, http.StatusOK)
	newDirectory := signed[wire.DirectoryResponse](t, legacy, http.MethodGet, "/devices?"+optIn, nil, http.StatusOK)
	if len(legacyDirectory.Devices) != 1 || len(newDirectory.Devices) != 2 ||
		directoryMember(t, newDirectory, linux.Device.UUID).Platform != wire.PlatformLinux || legacyDirectory.Rev != newDirectory.Rev {
		t.Fatal("legacy and opted-in directory projections do not agree")
	}
	path := eventPath(cursor, 0)
	legacyEvents := signed[wire.EventsResponse](t, legacy, http.MethodGet, path, nil, http.StatusOK)
	newEvents := signed[wire.EventsResponse](t, legacy, http.MethodGet, path+"&"+optIn, nil, http.StatusOK)
	if len(legacyEvents.Events) != 1 || legacyEvents.Events[0].Type != wire.EventDirectoryChanged ||
		len(newEvents.Events) != 2 || newEvents.Events[0].Type != wire.EventNewDevice || legacyEvents.Cursor != newEvents.Cursor {
		t.Fatal("filtering Linux login events changed legacy directory invalidation or cursor")
	}
}
