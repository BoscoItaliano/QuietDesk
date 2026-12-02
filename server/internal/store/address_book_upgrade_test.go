package store

import (
	"io/fs"
	"path/filepath"
	"testing"
)

func TestAddressBookMigrationFromVersion18(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	path := filepath.Join(root, DatabaseName)
	old, err := openDatabase(path, "rwc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { old.Close() })
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files[:18] {
		ddl, err := migrations.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := old.Exec(string(ddl)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := old.Exec(`
		INSERT INTO meta VALUES('schema_version','18');
		INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at,directory_rev)
			VALUES('owner','owner','Owner','synthetic',1,1,27);
		INSERT INTO devices(uuid,account_id,nid,name,platform,model,app_version,os_version,sign_pub,caps_json,created_at)
			VALUES('device','owner',123456789,'Target','macos','','','',X'01','[]',1);
		INSERT INTO managed_machines(id,account_id,sign_pub,state,device_uuid)
			VALUES('machine','owner',X'02','bound','device');
		INSERT INTO wake_members(machine,account,site) VALUES('machine','owner','site');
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
		var entries, receipts, nid, directoryRev int
		var site string
		err = db.QueryRow(`SELECT (SELECT COUNT(*) FROM address_book_entries),
			(SELECT COUNT(*) FROM address_book_receipts),d.nid,a.directory_rev,w.site
			FROM wake_members w JOIN managed_machines m ON m.id=w.machine AND m.state='bound'
			JOIN devices d ON d.uuid=m.device_uuid JOIN accounts a ON a.id=d.account_id`).
			Scan(&entries, &receipts, &nid, &directoryRev, &site)
		version, versionErr := currentVersion(ctx, db, len(files))
		db.Close()
		if err != nil || versionErr != nil || version != len(files) ||
			entries != 0 || receipts != 0 || nid != 123456789 || directoryRev != 27 || site != "site" {
			t.Fatalf("unexpected upgraded state: entries %d receipts %d NID %d rev %d site %q version %d (%v, %v)",
				entries, receipts, nid, directoryRev, site, version, err, versionErr)
		}
	}
	backups, err := filepath.Glob(path + ".backup-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected a single pre-upgrade backup, got %v (%v)", backups, err)
	}
	backup, err := openDatabase(backups[0], "ro")
	if err != nil {
		t.Fatal(err)
	}
	defer backup.Close()
	if version, err := currentVersion(ctx, backup, 18); err != nil || version != 18 {
		t.Fatalf("previous binary could not read backup schema: %d (%v)", version, err)
	}
}
