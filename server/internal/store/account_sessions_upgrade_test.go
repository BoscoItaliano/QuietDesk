package store

import (
	"database/sql"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func accountSessionDatabase47(t *testing.T) (string, *sql.DB) {
	t.Helper()
	root := t.TempDir()
	old, err := sql.Open("sqlite", filepath.Join(root, DatabaseName))
	if err != nil {
		t.Fatal(err)
	}
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil || len(files) < 48 || files[47] != "migrations/048_account_sessions.sql" {
		t.Fatalf("migration order: %v, %v", files, err)
	}
	for _, name := range files[:47] {
		ddl, err := migrations.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := old.Exec(string(ddl)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := old.Exec(`INSERT INTO meta VALUES('schema_version','47');
		INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at)
			VALUES('owner','owner','Synthetic owner','synthetic',1,1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at)
 VALUES('other','other','Other','synthetic',1,1);
 INSERT INTO devices(uuid,account_id,nid,name,platform,model,app_version,os_version,sign_pub,caps_json,created_at)
 VALUES('v','owner',123456789,'v','mac','','','',X'01','{}',1),
 ('h','owner',123456788,'h','mac','','','',X'02','{}',1),
 ('x','other',123456787,'x','mac','','','',X'03','{}',1)`); err != nil {
		t.Fatal(err)
	}
	return root, old
}

func TestAccountSessionsUpgradeFrom47(t *testing.T) {
	ctx := t.Context()
	root, old := accountSessionDatabase47(t)
	add := func(kind, actor, peer, detail string) {
		t.Helper()
		if _, err := old.Exec(`INSERT INTO audit(at,actor_kind,actor_id,action,target,ip,detail_json)
 VALUES(1000,?,?,'session.report',?,'',?)`, kind, actor, peer, detail); err != nil {
			t.Fatal(err)
		}
	}
	report := func(role, route string, start int) string {
		return fmt.Sprintf(`{"mode":"account","role":"%s","route":"%s","result":"ok","startedAt":%d,"endedAt":%d}`, role, route, start, start+10)
	}
	add("device", "v", "h", report("viewer", "publicDirect", 100))
	add("device", "v", "h", report("viewer", "relay", 100))
	add("device", "v", "h", report("viewer", "relay", 150))
	add("device", "h", "v", report("host", "lan", 151))
	add("device", "h", "v", report("host", "lan", 101))
	add("device", "h", "v", report("host", "line", 500))
	add("device", "v", "h", report("viewer", "lan", 1200))
	valid := report("viewer", "lan", 700)
	for _, detail := range []string{"{", "{}", strings.Replace(valid, "700", "true", 1), strings.Replace(valid, "700", `"700"`, 1), strings.Replace(valid, `"lan"`, "[]", 1), strings.Replace(valid, "710", "699", 1)} {
		add("device", "v", "h", detail)
	}
	add("device", "v", "x", valid)
	add("device", "v", "missing", valid)
	add("device", "v", "v", valid)
	add("account", "v", "h", valid)
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(ctx, root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count, matched int
	if err := db.QueryRow(`SELECT count(*),sum(
 (viewer_started_at=100 AND host_started_at=101 AND route='publicDirect') OR
 (viewer_started_at=150 AND host_started_at=151 AND route='relay') OR
 (viewer_started_at IS NULL AND host_started_at=500 AND route='line') OR
 (viewer_started_at=1200 AND host_started_at IS NULL AND started_at=990 AND ended_at=1000))
 FROM account_sessions`).Scan(&count, &matched); err != nil || count != 4 || matched != 4 {
		t.Fatalf("upgraded %d rows, matched %d: %v", count, matched, err)
	}
}

func TestAccountSessionsUpgradeLargeHistory(t *testing.T) {
	root, old := accountSessionDatabase47(t)
	if _, err := old.Exec(`WITH RECURSIVE starts(s) AS (
    VALUES(30) UNION ALL SELECT s+30 FROM starts WHERE s<8000*30
 ), sides(actor,peer,role,delta) AS (VALUES('v','h','viewer',0),('h','v','host',1))
 INSERT INTO audit(at,actor_kind,actor_id,action,target,ip,detail_json)
 SELECT s+12,'device',actor,'session.report',peer,'',
    json_object('mode','account','role',role,'route','lan','result','ok','startedAt',s+delta,'endedAt',s+delta+10)
 FROM starts CROSS JOIN sides`); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	db, err := Open(t.Context(), root, false)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	t.Logf("upgrade 16000 reports: %s", elapsed)
	var total, paired int
	if err := db.QueryRow(`SELECT count(*),count(CASE WHEN host_started_at=viewer_started_at+1 AND host_ended_at=viewer_ended_at+1 THEN 1 END)
 FROM account_sessions`).Scan(&total, &paired); err != nil || total != 8000 || paired != 8000 {
		t.Fatalf("rows %d, paired %d: %v", total, paired, err)
	}
	if elapsed >= 10*time.Second {
		t.Fatalf("upgrade took %s, want < 10s", elapsed)
	}
}

func TestAccountSessionTrafficUpgrade48(t *testing.T) {
	root, old := accountSessionDatabase47(t)
	ddl, err := migrations.ReadFile("migrations/048_account_sessions.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = old.Exec(string(ddl) + `
 UPDATE meta SET value='48' WHERE key='schema_version';
 INSERT INTO account_sessions(account_id,viewer_device,host_device,route,result,started_at,ended_at,viewer_started_at,received_at)
 VALUES('owner','v','h','lan','ok',1,2,1,2)`); err != nil {
		t.Fatal(err)
	}
	if err = old.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(t.Context(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err = db.QueryRow(`UPDATE account_sessions SET viewer_sent=3,viewer_received=4,bytes=7
 WHERE coalesce(viewer_sent,viewer_received,viewer_direct_sent,viewer_direct_received,
 host_sent,host_received,host_direct_sent,host_direct_received,bytes,direct_bytes) IS NULL RETURNING bytes`).Scan(&n); err != nil || n != 7 {
		t.Fatalf("upgraded traffic %d: %v", n, err)
	}
}
