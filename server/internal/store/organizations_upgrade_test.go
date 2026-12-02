package store

import (
	"context"
	"database/sql"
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

func TestOrganizationAuditMigrationAfterRestoreFromVersion24(t *testing.T) {
	const previous = 24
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
	for _, name := range files[:previous] {
		ddl, err := migrations.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := old.Exec(string(ddl)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := old.Exec(`INSERT INTO meta VALUES('schema_version','24');
		INSERT INTO audit (at,actor_kind,actor_id,action,target,ip,detail_json,account_id)
		VALUES(1,'device','device','organization.grant.claimed','grant','','{"organizationId":"tenant","machineId":"machine"}','account'),
		      (1,'device','device','session.report','device','','{"organizationId":"tenant","reason":"synthetic"}','account');`); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	restored := t.TempDir()
	if err := Restore(t.Context(), restored, path, func(context.Context, *sql.DB) error { return nil }); err != nil {
		t.Fatal(err)
	}
	stage, err := openDatabase(filepath.Join(restored, DatabaseName), "ro")
	if err != nil {
		t.Fatal(err)
	}
	version, err := currentVersion(t.Context(), stage, len(files))
	stage.Close()
	if err != nil || version != previous {
		t.Fatalf("restored schema = %d, want %d: %v", version, previous, err)
	}
	db, err := Open(t.Context(), restored, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var resource, correlation, outcome string
	err = db.QueryRow(`SELECT organization_resource,correlation_id,outcome FROM audit WHERE organization_id='tenant'`).
		Scan(&resource, &correlation, &outcome)
	if err != nil || resource != "machine" || correlation != "grant" || outcome != "ok" {
		t.Fatalf("legacy organization audit was not retained: %q %q %q (%v)", resource, correlation, outcome, err)
	}
	var personal int
	err = db.QueryRow(`SELECT count(*) FROM audit
		WHERE action='session.report' AND organization_id IS NULL AND json_extract(detail_json,'$.reason')='synthetic'`).Scan(&personal)
	if err != nil || personal != 1 {
		t.Fatalf("legacy personal audit changed: %d (%v)", personal, err)
	}
}
