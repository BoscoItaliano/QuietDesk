package lines

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/events"
	"quietdesk/server/internal/secret"
	"quietdesk/server/internal/store"
	"quietdesk/server/internal/testheadscale"
)

func serviceFixture(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	db, err := store.Open(ctx, t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	key := sha256.Sum256([]byte("synthetic WP05 master key seed"))
	cipher, err := secret.New(key)
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.Func(time.Now)
	return New(ctx, db, cipher, clk, events.New(db, clk)), db
}

func addDevice(t *testing.T, db *sql.DB, n int) auth.Actor {
	t.Helper()
	id := fmt.Sprintf("%08x-0a11-4000-8000-%012x", n, n)
	device := fmt.Sprintf("%08x-0de7-4000-8000-%012x", n, n)
	if _, err := db.ExecContext(t.Context(), `INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at)
		VALUES(?,?,'Synthetic','test',0,0)`, id, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `INSERT INTO devices
		(uuid,account_id,nid,name,platform,model,app_version,os_version,sign_pub,caps_json,created_at)
		VALUES(?,?,?,'Synthetic node','macos','','0.8.0','',X'00','[]',0)`, device, id, 100000000+n); err != nil {
		t.Fatal(err)
	}
	return auth.Actor{AccountID: id, DeviceUUID: device}
}

func fakeInstance(t *testing.T) *testheadscale.Fake {
	t.Helper()
	head := testheadscale.New()
	t.Cleanup(head.Close)
	return head
}

func install(t *testing.T, s *Service, head *testheadscale.Fake, maxAccounts, maxNodes int) Instance {
	t.Helper()
	i, err := s.UpsertInstance(t.Context(), InstanceConfig{
		Instance: Instance{Name: "Fixture", ControlURL: head.URL, Enabled: true,
			MaxAccounts: maxAccounts, MaxNodes: maxNodes, GrantsEnabled: true, MaxActiveGrants: 4},
		APIKey: testheadscale.APIKey,
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	return i
}

func enroll(t *testing.T, s *Service, who auth.Actor) {
	t.Helper()
	enrollment, err := s.Enroll(t.Context(), who)
	if err != nil {
		t.Fatal(err)
	}
	if enrollment.AuthKey == "" || enrollment.Mode != "authKey" || enrollment.ExpiresAt <= time.Now().Unix() {
		t.Fatal("incomplete enrollment response")
	}
}

func TestAssignmentCapacityAndHealth(t *testing.T) {
	s, db := serviceFixture(t)
	a := addDevice(t, db, 1)
	b := addDevice(t, db, 2)
	c := addDevice(t, db, 3)
	first := fakeInstance(t)
	i := install(t, s, first, 2, 8)
	if first.Policy() != `{"acls":[]}` {
		t.Fatal("new public network did not start deny-all")
	}
	enroll(t, s, a)
	enroll(t, s, a)
	if users, writes, _, _ := first.Stats(); users != 1 || writes != 2 {
		t.Fatalf("duplicate user or policy writes: users=%d writes=%d", users, writes)
	}
	second := fakeInstance(t)
	j := install(t, s, second, 1, 1)
	enroll(t, s, b)
	allocated, err := readAssignment(t.Context(), db, b.AccountID)
	if err != nil || allocated.instance != j.ID {
		t.Fatal("allocator did not select the least populated instance")
	}
	enroll(t, s, c)
	d := addDevice(t, db, 4)
	list, err := s.List(t.Context(), d)
	if err != nil || list.Lines[0].Available || list.Lines[0].Reason != "capacity" {
		t.Fatalf("remaining capacity was reported incorrectly: %+v %v", list, err)
	}
	first.Unhealthy(true)
	for k := 0; k < 3; k++ {
		if _, err := s.CheckInstance(t.Context(), i.ID); err == nil {
			t.Fatal("upstream failure was hidden")
		}
	}
	list, err = s.List(t.Context(), a)
	if err != nil || list.Lines[0].Reason != "unhealthy" || list.Lines[0].Available {
		t.Fatalf("assigned account lost its unhealthy state: %+v %v", list, err)
	}
}

func TestFirstPublicAssignmentNotifiesItsOwnerAndHealthNotifiesBoth(t *testing.T) {
	s, db := serviceFixture(t)
	head := fakeInstance(t)
	instance := install(t, s, head, 4, 8)
	first, second := addDevice(t, db, 101), addDevice(t, db, 102)

	count := func(account string) int {
		t.Helper()
		var events int
		if err := db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM events WHERE account_id=? AND type=?",
			account, wire.EventLinesChanged).Scan(&events); err != nil {
			t.Fatal(err)
		}
		return events
	}

	enroll(t, s, first)
	enroll(t, s, second)
	enroll(t, s, second)
	if count(first.AccountID) != 1 || count(second.AccountID) != 1 {
		t.Fatal("first assignment did not publish one event to its own account")
	}
	head.Unhealthy(true)
	for range 3 {
		if _, err := s.CheckInstance(t.Context(), instance.ID); err == nil {
			t.Fatal("expected upstream health failure")
		}
	}
	if count(first.AccountID) != 2 || count(second.AccountID) != 2 {
		t.Fatal("the instance-wide health change did not notify both assigned accounts")
	}
}

func TestPolicyConfirmationDeterminismAndRetry(t *testing.T) {
	s, db := serviceFixture(t)
	head := fakeInstance(t)
	head.SetForeignPolicy("{}")
	cfg := InstanceConfig{Instance: Instance{Name: "Fixture", ControlURL: "https://public.example.test", ManagementURL: head.URL,
		MaxAccounts: 8, MaxNodes: 8, Enabled: true, GrantsEnabled: true, MaxActiveGrants: 4}, APIKey: testheadscale.APIKey}
	if _, err := s.UpsertInstance(t.Context(), cfg, false); !errors.Is(err, ErrPolicyConfirmation) || head.Policy() != "{}" {
		t.Fatal("existing upstream policy was overwritten without approval")
	}
	i, err := s.UpsertInstance(t.Context(), cfg, true)
	if err != nil {
		t.Fatal(err)
	}
	a := addDevice(t, db, 7)
	enroll(t, s, a)
	list, err := s.List(t.Context(), a)
	if err != nil || list.Lines[0].ControlURL != cfg.ControlURL {
		t.Fatal("device did not receive exactly the public control URL")
	}
	grants := []Grant{
		{ID: "c", Source: netip.MustParseAddr("100.64.0.4"), Target: netip.MustParseAddr("100.64.0.8"), Port: 5908},
		{ID: "a", Source: netip.MustParseAddr("fd7a:115c:a1e0::1"), Target: netip.MustParseAddr("fd7a:115c:a1e0::2"), Port: 5908},
	}
	head.FailWrites(1)
	version, err := s.SetGrants(t.Context(), i.ID, grants)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.WaitForPolicy(t.Context(), i.ID, version); err != nil {
		t.Fatal("policy write did not recover after a transient upstream error", err)
	}
	before := head.Policy()
	_, writes, _, _ := head.Stats()
	if !strings.Contains(before, "[fd7a:115c:a1e0::2]:5908") ||
		strings.Index(before, "fd7a:115c:a1e0::1") > strings.Index(before, "100.64.0.4") {
		t.Fatal("grant rule ordering or IPv6 formatting differs")
	}
	grants[0], grants[1] = grants[1], grants[0]
	version, err = s.SetGrants(t.Context(), i.ID, grants)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.WaitForPolicy(t.Context(), i.ID, version); err != nil {
		t.Fatal(err)
	}
	if _, current, _, _ := head.Stats(); current != writes || head.Policy() != before {
		t.Fatal("identical policy was rewritten")
	}
}

func TestVerifiedOwnershipFencesRebindAndRevocation(t *testing.T) {
	s, db := serviceFixture(t)
	head := fakeInstance(t)
	i := install(t, s, head, 6, 8)
	a := addDevice(t, db, 9)
	b := addDevice(t, db, 10)
	enroll(t, s, a)
	owner, err := readAssignment(t.Context(), db, a.AccountID)
	if err != nil {
		t.Fatal(err)
	}
	nodeID := head.AddNode(owner.userName, "qd-100000009", "100.64.0.9", "fd7a:115c:a1e0::9")
	report := func(ip string, verify bool) {
		t.Helper()
		result, err := s.ReportNode(t.Context(), a, wire.LineNodeRequest{Hostname: "qd-100000009", IP: ip})
		if err != nil || !result.OK || result.Verified != verify {
			t.Fatalf("verified=%v, want=%v: %v", result.Verified, verify, err)
		}
	}
	report("100.64.0.10", false)
	report("fd7a:115c:a1e0::9", true)
	var ip, accountID, instanceID string
	if err := db.QueryRowContext(t.Context(), "SELECT ip,account_id,hs_instance_id FROM device_nodes WHERE device_uuid=?",
		a.DeviceUUID).Scan(&ip, &accountID, &instanceID); err != nil || ip != "fd7a:115c:a1e0::9" || accountID != a.AccountID || instanceID != i.ID {
		t.Fatal("stored address lacks its authenticated ownership")
	}
	if err := s.ClearOrphan(t.Context(), i.ID, nodeID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("orphan cleanup accepted the verified device")
	}
	orphan := head.AddNode(owner.userName, "qd-100000011", "100.64.0.11")
	if err := s.Reconcile(t.Context(), i.ID); err != nil {
		t.Fatal(err)
	}
	instances, err := s.ListInstances(t.Context())
	if err != nil || len(instances[0].Health.Orphans) != 1 || instances[0].Health.Orphans[0].ID != orphan {
		t.Fatal("reconciliation did not distinguish the orphan from the verified device", err)
	}
	if err := s.ClearOrphan(t.Context(), i.ID, orphan); err != nil {
		t.Fatal("orphan was not cleared", err)
	}

	_, err = db.ExecContext(t.Context(), "UPDATE devices SET account_id=? WHERE uuid=?", b.AccountID, a.DeviceUUID)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRowContext(t.Context(), "SELECT count(*) FROM device_nodes WHERE device_uuid=?", a.DeviceUUID).Scan(&count); err != nil || count != 0 {
		t.Fatal("old tailnet address survived UUID reassignment")
	}
	if err := s.Clean(t.Context()); err != nil {
		t.Fatal(err)
	}
	if users, _, nodes, keys := head.Stats(); users != 1 || nodes != 0 || keys != 0 {
		t.Fatalf("cleanup should remove the old node and keys only: users=%d nodes=%d keys=%d", users, nodes, keys)
	}
	a.AccountID = b.AccountID
	enroll(t, s, a)
	newOwner, err := readAssignment(t.Context(), db, a.AccountID)
	if err != nil || newOwner.userID == owner.userID {
		t.Fatal("accounts shared a Headscale user")
	}
	head.AddNode(newOwner.userName, "qd-100000009", "100.64.0.9")
	if _, err := db.ExecContext(t.Context(), "UPDATE devices SET status='revoked' WHERE uuid=?", a.DeviceUUID); err != nil {
		t.Fatal(err)
	}
	if err := s.Clean(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, _, nodes, keys := head.Stats(); nodes != 0 || keys != 0 {
		t.Fatalf("revoked device still has upstream nodes or keys")
	}
}
