package store

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"testing"
)

func TestWakeMigrationPreservesVersion17MachineBinding(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, DatabaseName)
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files[:17] {
		ddl, err := migrations.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := old.Exec(string(ddl)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := old.Exec(`
		INSERT INTO meta VALUES('schema_version','17');
		INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at)
			VALUES('owner','owner','Owner','synthetic',1,1);
		INSERT INTO devices(uuid,account_id,nid,name,platform,model,app_version,os_version,sign_pub,caps_json,created_at)
			VALUES('device','owner',123456789,'Target','macos','','','',X'01','[]',1);
		INSERT INTO managed_machines(id,account_id,sign_pub,state,device_uuid,version,last_seen_at)
			VALUES('machine','owner',X'02','bound','device',3,40);
	`); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(t.Context(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var bound string
	var seen, members int
	if err := db.QueryRow(`SELECT device_uuid,last_seen_at,(SELECT count(*) FROM wake_members)
		FROM managed_machines WHERE id='machine' AND state='bound' AND version=3`).Scan(&bound, &seen, &members); err != nil ||
		bound != "device" || seen != 40 || members != 0 {
		t.Fatalf("upgrade lost binding or opted in a machine: %q %d %d %v", bound, seen, members, err)
	}
	backups, err := filepath.Glob(path + ".backup-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected one pre-upgrade backup, got %v, %v", backups, err)
	}
}
