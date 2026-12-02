package store

import (
	"io/fs"
	"path/filepath"
	"testing"
)

func TestOrganizationsMigrationFromVersion21(t *testing.T) {
	const previous = 21
	ctx := t.Context()
	root := t.TempDir()
	path := filepath.Join(root, DatabaseName)
	old, err := openDatabase(path, "rwc")
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files[:previous] {
		ddl, err := migrations.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := old.Exec(string(ddl)); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
	}
	if _, err := old.Exec(`
		INSERT INTO meta VALUES('schema_version','21');
		INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at,directory_rev)
		    VALUES('old','old','Old account','synthetic',1,1,27);
		INSERT INTO devices(uuid,account_id,nid,name,platform,model,app_version,os_version,sign_pub,caps_json,created_at)
		    VALUES('device','old',123456789,'Device','windows','','','',X'01','[]',1);
		INSERT INTO managed_machines(id,account_id,sign_pub,state,device_uuid)
		    VALUES('machine','old',X'02','bound','device');
		INSERT INTO address_book_entries(account_id,ref_kind,ref_id,version,deleted,value_json)
		    VALUES('old','machine','machine',1,0,'{}');
	`); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		db, err := Open(ctx, root, false)
		if err != nil {
			t.Fatal(err)
		}
		var revision, organizations int
		err = db.QueryRow(`SELECT a.directory_rev,(SELECT count(*) FROM organizations)
			FROM accounts a JOIN devices d ON d.account_id=a.id JOIN managed_machines m ON m.device_uuid=d.uuid
			JOIN address_book_entries b ON b.account_id=a.id AND b.ref_id=m.id
			WHERE a.id='old' AND m.state='bound' AND b.version=1 AND d.nid=123456789`).Scan(&revision, &organizations)
		db.Close()
		if err != nil || revision != 27 || organizations != 0 {
			t.Fatalf("legacy inventory after upgrade: rev=%d organizations=%d err=%v", revision, organizations, err)
		}
	}
	backups, err := filepath.Glob(path + ".backup-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected one migration backup, found %v (%v)", backups, err)
	}
	backup, err := openDatabase(backups[0], "ro")
	if err != nil {
		t.Fatal(err)
	}
	defer backup.Close()
	if version, err := currentVersion(ctx, backup, previous); err != nil || version != previous {
		t.Fatalf("backup schema=%d (%v)", version, err)
	}
}
