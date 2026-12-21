package sessions

import (
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/store"
)

func TestRecordAccountReport(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at)
 VALUES('owner','owner','Owner','synthetic',1,1)`); err != nil {
		t.Fatal(err)
	}
	send := func(role string, start, end int64) {
		t.Helper()
		reporter, peer, route, result := "v", "h", "publicDirect", "ok"
		if role == "host" {
			reporter, peer, route, result = "h", "v", "line", "failed"
		}
		r := wire.SessionAuditRequest{Peer: peer, Role: role, Mode: "account", Route: route, Result: result, StartedAt: start, EndedAt: end}
		if err := RecordAccountReport(ctx, tx, "owner", reporter, r, 5000); err != nil {
			t.Fatal(err)
		}
	}
	check := func(where string, want int) {
		t.Helper()
		var n int
		if err := tx.QueryRow("SELECT count(*) FROM account_sessions WHERE " + where).Scan(&n); err != nil || n != want {
			t.Fatalf("%s: got %d, want %d: %v", where, n, want, err)
		}
	}
	if err := RecordAccountReport(ctx, tx, "owner", "v", wire.SessionAuditRequest{Peer: "v", Role: "viewer", Route: "lan", Result: "ok", StartedAt: 1, EndedAt: 2}, 5000); err != nil {
		t.Fatal(err)
	}
	check("1", 0)
	send("viewer", 100, 110)
	send("host", 101, 111)
	send("host", 101, 112)
	send("viewer", 100, 110)
	check("1", 1)
	check("viewer_started_at=100 AND host_started_at=101 AND host_ended_at=112 AND route='publicDirect' AND result='ok' AND ended_at=110", 1)
	send("host", 500, 510)
	send("host", 550, 560)
	send("viewer", 549, 559)
	send("viewer", 499, 509)
	check("1", 3)
	check("viewer_started_at=host_started_at-1 AND route='publicDirect' AND started_at=viewer_started_at", 3)
	send("viewer", 1000, 1010)
	send("host", 1131, 1141)
	check("1", 5)
	send("viewer", 6000, 6010)
	check("started_at=4990 AND ended_at=5000 AND viewer_started_at=6000 AND viewer_ended_at=6010", 1)
	send("viewer", 2000, 2010)
	send("viewer", 2020, 2030)
	send("host", 2010, 2020)
	check("viewer_started_at=2000 AND host_started_at=2010", 1)
	send("host", 2150, 2160)
	check("viewer_started_at=2020 AND host_started_at=2150", 1)
}

func TestRecordAccountReportLargeHistory(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at)
 VALUES('owner','owner','Owner','synthetic',1,1);
 WITH RECURSIVE starts(s) AS (VALUES(30) UNION ALL SELECT s+30 FROM starts WHERE s<100000*30)
 INSERT INTO account_sessions(account_id,viewer_device,host_device,route,result,started_at,ended_at,
 viewer_started_at,viewer_ended_at,host_started_at,host_ended_at,received_at)
 SELECT 'owner','v','h','lan','ok',s,s+10,s,s+10,s+1,s+11,s+12 FROM starts`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	for i := int64(1); i <= 100; i++ {
		s := (100000 + i) * 30
		r := wire.SessionAuditRequest{Peer: "h", Role: "viewer", Mode: "account", Route: "lan", Result: "ok", StartedAt: s, EndedAt: s + 10}
		if err := RecordAccountReport(ctx, tx, "owner", "v", r, s+11); err != nil {
			t.Fatal(err)
		}
		r.Peer, r.Role, r.StartedAt, r.EndedAt = "v", "host", s+1, s+11
		if err := RecordAccountReport(ctx, tx, "owner", "h", r, s+12); err != nil {
			t.Fatal(err)
		}
	}
	elapsed := time.Since(start)
	t.Logf("200 reports after 100000 sessions: %s", elapsed)
	var total, paired int
	if err := tx.QueryRow(`SELECT count(*),count(CASE WHEN host_started_at=viewer_started_at+1 AND host_ended_at=viewer_ended_at+1 THEN 1 END)
 FROM account_sessions WHERE id>100000`).Scan(&total, &paired); err != nil || total != 100 || paired != 100 {
		t.Fatalf("new rows %d, paired %d: %v", total, paired, err)
	}
	if elapsed >= 2*time.Second {
		t.Fatalf("200 reports took %s, want < 2s", elapsed)
	}
}

func TestAccountSessionTraffic(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at)
 VALUES('owner','owner','Owner','synthetic',1,1)`); err != nil {
		t.Fatal(err)
	}
	send := func(role, route string, traffic *wire.SessionTraffic, total, direct int64) {
		t.Helper()
		reporter, peer := "v", "h"
		if role == "host" {
			reporter, peer = peer, reporter
		}
		r := wire.SessionAuditRequest{Peer: peer, Role: role, Mode: "account", Route: route, Result: "ok", StartedAt: 1, EndedAt: 2, Traffic: traffic}
		if err := RecordAccountReport(ctx, tx, "owner", reporter, r, 3); err != nil {
			t.Fatal(err)
		}
		var count, b, d int64
		if err := tx.QueryRow("SELECT count(*),ifnull(bytes,-1),ifnull(direct_bytes,-1) FROM account_sessions").Scan(&count, &b, &d); err != nil || count != 1 || b != total || d != direct {
			t.Fatalf("%s %s: rows=%d bytes=%d direct=%d, want 1 %d %d: %v", role, route, count, b, d, total, direct, err)
		}
	}
	a, b := int64(4), int64(5)
	split := &wire.SessionTraffic{Sent: 10, Received: 20, DirectSent: &a, DirectReceived: &b}
	full := &wire.SessionTraffic{Sent: 25, Received: 3}
	send("viewer", "relay", split, 30, 9)
	send("host", "lan", full, 35, 29)
	send("viewer", "publicDirect", nil, 28, 28)
	send("host", "relay", full, 28, -1)
	send("viewer", "publicDirect", split, 35, 9)
	send("viewer", "publicDirect", full, 50, 28)
	send("host", "relay", nil, 28, 28)
	send("viewer", "lan", nil, -1, -1)
	send("viewer", "lan", &wire.SessionTraffic{}, 0, 0)

	if _, err := tx.Exec("DELETE FROM account_sessions"); err != nil {
		t.Fatal(err)
	}
	send("host", "lan", full, 28, 28)
	send("host", "relay", full, 28, -1)
	send("viewer", "relay", split, 35, 9)
}
