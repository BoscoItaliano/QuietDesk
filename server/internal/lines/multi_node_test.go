package lines

import (
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
	"quietdesk/server/internal/testheadscale"
)

func addPublicNodesDevice(t *testing.T, db *sql.DB, n int) auth.Actor {
	t.Helper()
	actor := addDevice(t, db, n)
	if _, err := db.ExecContext(t.Context(),
		`UPDATE devices SET caps_json=? WHERE uuid=?`,
		`["host","viewer","qdax1","`+wire.CapPublicNodes+`"]`, actor.DeviceUUID); err != nil {
		t.Fatal(err)
	}
	return actor
}

func TestDisabledPublicInstanceWithdrawsExistingAccess(t *testing.T) {
	s, db := serviceFixture(t)
	ctx := t.Context()
	head := fakeInstance(t)
	item := install(t, s, head, 8, 16)
	multi, legacy := addPublicNodesDevice(t, db, 1), addDevice(t, db, 2)
	for _, actor := range []auth.Actor{multi, legacy} {
		enroll(t, s, actor)
	}
	allow := head.Policy()
	if allow == `{"acls":[]}` {
		t.Fatal("missing initial same-account access")
	}
	if err := s.SetDrain(ctx, item.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnrollInstance(ctx, addPublicNodesDevice(t, db, 3), item.ID); err == nil {
		t.Fatal("a new account enrolled during drain")
	}
	if _, err := s.EnrollInstance(ctx, multi, item.ID); err != nil || head.Policy() != allow {
		t.Fatalf("drain affected existing access: %v", err)
	}
	directoryRev := func() int64 {
		t.Helper()
		var rev int64
		if err := db.QueryRowContext(ctx, "SELECT directory_rev FROM accounts WHERE id=?", multi.AccountID).Scan(&rev); err != nil {
			t.Fatal(err)
		}
		return rev
	}
	before := directoryRev()
	item.Enabled = false
	if _, err := s.UpsertInstance(ctx, InstanceConfig{Instance: item}, false); err != nil {
		t.Fatal(err)
	}
	if head.Policy() != `{"acls":[]}` {
		t.Error("disabled instance still permits same-account traffic")
	}
	if directoryRev() <= before {
		t.Error("assigned devices did not receive a directory change")
	}
	for _, actor := range []auth.Actor{multi, legacy} {
		list, err := s.List(ctx, actor)
		if err != nil || len(list.Lines) != 1 || list.Lines[0].Available || list.Lines[0].Reason != "disabled" {
			t.Fatalf("disabled instance still offered: %+v %v", list, err)
		}
	}
	if _, err := s.EnrollInstance(ctx, multi, item.ID); err == nil {
		t.Fatal("multi-node device re-enrolled on disabled instance")
	}
	if _, err := s.Enroll(ctx, legacy); err == nil {
		t.Fatal("legacy device re-enrolled on disabled instance")
	}
	if err := s.WaitForPolicy(ctx, item.ID, s.schedule(item.ID, nil, false)); err != nil || head.Policy() != `{"acls":[]}` {
		t.Errorf("background policy refresh left access enabled: %v", err)
	}
	item.Enabled = true
	restored, err := s.UpsertInstance(ctx, InstanceConfig{Instance: item}, false)
	if err != nil || !restored.Drain || restored.AccountCount != 2 || head.Policy() != allow {
		t.Fatalf("re-enabling did not restore original assignments, rules and drain: %v", err)
	}
}

func TestMultiPublicNodesEnrollPolicyAndDualEndpointGrantSelection(t *testing.T) {
	s, db := serviceFixture(t)
	viewer := addPublicNodesDevice(t, db, 10)
	host := addPublicNodesDevice(t, db, 11)
	legacy := addDevice(t, db, 12)

	headA := fakeInstance(t)
	headB := fakeInstance(t)
	instA, err := s.UpsertInstance(t.Context(), InstanceConfig{
		Instance: Instance{Name: "East-CN", ControlURL: headA.URL, Enabled: true,
			MaxAccounts: 10, MaxNodes: 10, GrantsEnabled: true, MaxActiveGrants: 4},
		APIKey: testheadscale.APIKey,
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	instB, err := s.UpsertInstance(t.Context(), InstanceConfig{
		Instance: Instance{Name: "Singapore", ControlURL: headB.URL, Enabled: true,
			MaxAccounts: 10, MaxNodes: 10, GrantsEnabled: true, MaxActiveGrants: 4},
		APIKey: testheadscale.APIKey,
	}, false)
	if err != nil {
		t.Fatal(err)
	}

	// public-nodes1 client sees all enabled public nodes + default auto policy.
	list, err := s.List(t.Context(), viewer)
	if err != nil {
		t.Fatal(err)
	}
	if list.PublicNetwork == nil {
		t.Fatal("missing publicNetwork policy for public-nodes1 client")
	}
	mode, fixedID, allowOverride := list.PublicNetwork.Effective()
	if mode != wire.PublicNetworkModeAuto || fixedID != "" || !allowOverride {
		t.Fatalf("unexpected default policy: mode=%q fixed=%q allow=%v", mode, fixedID, allowOverride)
	}
	if len(list.Lines) != 2 {
		t.Fatalf("expected 2 public lines, got %d: %+v", len(list.Lines), list.Lines)
	}
	for _, line := range list.Lines {
		if line.Kind != Platform || !wire.IsPlatformLineID(line.ID) || line.NodeID == "" || !line.Available {
			t.Fatalf("unexpected multi-node line: %+v", line)
		}
	}

	// Legacy client still receives single "platform" line with no publicNetwork policy.
	legacyList, err := s.List(t.Context(), legacy)
	if err != nil {
		t.Fatal(err)
	}
	if legacyList.PublicNetwork != nil || len(legacyList.Lines) != 1 || legacyList.Lines[0].ID != Platform {
		t.Fatalf("legacy client received incompatible lines response: %+v", legacyList)
	}

	// Both viewer and host enroll and verify on BOTH Headscale instances simultaneously.
	register := func(actor auth.Actor, inst Instance, head *testheadscale.Fake, ip string, nid int) {
		t.Helper()
		resp, err := s.EnrollInstance(t.Context(), actor, inst.ID)
		if err != nil {
			t.Fatalf("enroll %s on %s: %v", actor.AccountID, inst.Name, err)
		}
		if resp.AuthKey == "" || resp.ControlURL != inst.ControlURL {
			t.Fatalf("unexpected enroll response: %+v", resp)
		}
		owner, err := readAssignmentForInstance(t.Context(), db, actor.AccountID, inst.ID)
		if err != nil {
			t.Fatalf("read assignment: %v", err)
		}
		hostname := fmt.Sprintf("qd-%d", nid)
		head.AddNode(owner.userName, hostname, ip)
		report, err := s.ReportInstanceNode(t.Context(), actor, inst.ID, wire.LineNodeRequest{IP: ip, Hostname: hostname})
		if err != nil || !report.OK || !report.Verified {
			t.Fatalf("report node %s on %s: %+v %v", actor.AccountID, inst.Name, report, err)
		}
	}
	register(viewer, instA, headA, "100.64.1.10", 100000010)
	register(viewer, instB, headB, "100.64.2.10", 100000010)
	register(host, instA, headA, "100.64.1.11", 100000011)
	register(host, instB, headB, "100.64.2.11", 100000011)

	reserve := func(sessionID string, sel GrantSelection) SessionGrant {
		t.Helper()
		var instID string
		var grant SessionGrant
		now := time.Now().Unix()
		if err := store.Transaction(t.Context(), db, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(t.Context(), `INSERT INTO sessions
				(id,viewer_device,viewer_account,viewer_nid,viewer_epoch,host_device,host_account,host_nid,host_epoch,state,created_at,expires_at)
				VALUES(?,?,?,?,0,?,?,?,0,'offered',?,?)`,
				sessionID, viewer.DeviceUUID, viewer.AccountID, 100000010, host.DeviceUUID, host.AccountID, 100000011, now, now+120); err != nil {
				return err
			}
			var err error
			instID, err = s.ReserveSessionGrant(t.Context(), tx, sessionID, viewer, host, 5908, now+120, sel)
			if err != nil {
				return err
			}
			if instID == "" {
				return errors.New("no grant reserved")
			}
			grant, err = s.SessionGrant(t.Context(), tx, sessionID, 5908)
			return err
		}); err != nil {
			t.Fatalf("reserve %s: %v", sessionID, err)
		}
		if grant.Instance != instID {
			t.Fatalf("grant instance mismatch: %s vs %s", grant.Instance, instID)
		}
		return grant
	}
	release := func(sessionID string) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), `DELETE FROM sessions WHERE id=?`, sessionID); err != nil {
			t.Fatal(err)
		}
	}

	// Dual-endpoint auto selection: instA is faster for viewer (10ms) but slow for host (80ms) => sum 90ms;
	// instB is 15ms for viewer + 12ms for host => sum 27ms. Must pick instB!
	grant1 := reserve("sess-auto-optimal", GrantSelection{
		ViewerLatencies: map[string]int{instA.ID: 10, instB.ID: 15},
		HostLatencies:   map[string]int{instA.ID: 80, instB.ID: 12},
	})
	if grant1.Instance != instB.ID || grant1.Address != "100.64.2.11" {
		t.Fatalf("expected optimal instB (%s), got %+v", instB.ID, grant1)
	}
	release("sess-auto-optimal")

	// Fixed selection overrides latency and chooses instA.
	grant2 := reserve("sess-fixed-a", GrantSelection{
		ForcedInstanceID: instA.ID,
		ViewerLatencies:  map[string]int{instA.ID: 90, instB.ID: 5},
		HostLatencies:    map[string]int{instA.ID: 90, instB.ID: 5},
	})
	if grant2.Instance != instA.ID || grant2.Address != "100.64.1.11" {
		t.Fatalf("expected fixed instA (%s), got %+v", instA.ID, grant2)
	}
	release("sess-fixed-a")

	// If host is only running instA (e.g. host fixed to instA), auto viewer must select instA.
	grant3 := reserve("sess-host-running", GrantSelection{
		ViewerLatencies: map[string]int{instA.ID: 60, instB.ID: 5},
		HostLatencies:   map[string]int{instA.ID: 60, instB.ID: 5},
		HostRunning:     map[string]bool{instA.ID: true},
	})
	if grant3.Instance != instA.ID {
		t.Fatalf("expected host-running instA (%s), got %+v", instA.ID, grant3)
	}
	release("sess-host-running")

	// Admin pins fixed mode to instB and disables client override.
	allowFalse := false
	admin := auth.Actor{AccountID: viewer.AccountID}
	if err := s.SetPublicNetworkPolicy(t.Context(), admin, wire.PublicNetworkPolicy{
		Mode:                wire.PublicNetworkModeFixed,
		FixedNodeID:         instB.ID,
		AllowClientOverride: &allowFalse,
	}); err != nil {
		t.Fatal(err)
	}

	// Enrolling on non-fixed instA is blocked while locked to instB.
	if _, err := s.EnrollInstance(t.Context(), viewer, instA.ID); err == nil {
		t.Fatal("expected enrollment on non-fixed instance to be rejected when locked")
	} else {
		var fail auth.Failure
		if !errors.As(err, &fail) || fail.Response.Error.Code != wire.CodeLineUnavailable {
			t.Fatalf("expected CodeLineUnavailable, got %T %v", err, err)
		}
	}

	// Disabling or deleting the pinned fixed node is blocked.
	if _, err := s.UpsertInstance(t.Context(), InstanceConfig{
		Instance: Instance{ID: instB.ID, Name: instB.Name, ControlURL: instB.ControlURL, Enabled: false, MaxAccounts: 10, MaxNodes: 10},
	}, false); err == nil {
		t.Fatal("expected disabling pinned fixed node to fail")
	}
	if err := s.DeleteInstance(t.Context(), instB.ID); err == nil {
		t.Fatal("expected deleting pinned fixed node to fail")
	}

	// Restoring auto mode re-allows disabling.
	allowTrue := true
	if err := s.SetPublicNetworkPolicy(t.Context(), admin, wire.PublicNetworkPolicy{
		Mode:                wire.PublicNetworkModeAuto,
		AllowClientOverride: &allowTrue,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertInstance(t.Context(), InstanceConfig{
		Instance: Instance{ID: instB.ID, Name: instB.Name, ControlURL: instB.ControlURL, Enabled: false, MaxAccounts: 10, MaxNodes: 10},
	}, false); err != nil {
		t.Fatalf("expected disabling unpinned node to succeed: %v", err)
	}
}
