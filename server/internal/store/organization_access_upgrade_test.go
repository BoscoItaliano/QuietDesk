package store

import (
	"bytes"
	"context"
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestOrganizationAccessMigrationAndRestore(t *testing.T) {
	ctx := t.Context()
	verify := func(context.Context, *sql.DB) error { return nil }
	root := t.TempDir()
	db, err := openDatabase(filepath.Join(root, DatabaseName), "rwc")
	if err != nil {
		t.Fatal(err)
	}
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files[:30] {
		ddl, err := migrations.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(ddl)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if err := Transaction(ctx, db, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO meta VALUES('schema_version','30');
			INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at)
				VALUES('owner','owner','Owner','synthetic',1,1),('tech','tech','Technician','synthetic',1,1);
			INSERT INTO organizations(id,name,owner_id) VALUES('org','Synthetic Customer','owner');
			INSERT INTO organization_members VALUES('org','owner','member');
			INSERT INTO organization_groups VALUES('org','group','Devices');
			INSERT INTO devices(uuid,account_id,nid,name,platform,model,app_version,os_version,sign_pub,caps_json,created_at)
				VALUES('host','owner',123456789,'Host','macos','','','',X'01','[]',1),
				      ('device','tech',234567890,'Viewer','macos','','','',X'02','[]',1);
			INSERT INTO managed_machines(id,account_id,sign_pub,state,device_uuid)
				VALUES('machine','owner',X'03','bound','host');
			INSERT INTO organization_machines VALUES('machine','org','owner','group');
			INSERT INTO organization_grants
				(id,token_hash,organization_id,machine_id,audience,subject_account,subject_device,action,revision,machine_version,expires_at)
				VALUES('legacy',X'01','org','machine','host','owner','host','desktop',1,1,100);`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var legacy bool
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM organization_grants WHERE id='legacy' AND access_request_id IS NULL)`).Scan(&legacy); err != nil || !legacy {
		t.Fatalf("legacy grant preserved=%t (%v)", legacy, err)
	}
	backups, err := filepath.Glob(filepath.Join(root, DatabaseName+".backup-*"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected schema 30 backup, got %v (%v)", backups, err)
	}
	rollback := t.TempDir()
	if err := Restore(ctx, rollback, backups[0], verify); err != nil {
		t.Fatal(err)
	}
	old, err := openDatabase(filepath.Join(rollback, DatabaseName), "ro")
	if err != nil {
		t.Fatal(err)
	}
	version, err := currentVersion(ctx, old, 30)
	old.Close()
	if err != nil || version != 30 {
		t.Fatalf("rollback schema=%d (%v)", version, err)
	}

	if _, err := db.Exec(`INSERT INTO organization_delegations
		(id,organization_id,group_id,account_id,device_uuid,device_key,source_prefix,starts_at,ends_at)
		VALUES('delegation','org','group','tech','device',X'02','192.0.2.0/24',1,100);
		INSERT INTO organization_access_requests
		(id,delegation_id,machine_id,machine_version,org_revision,policy_revision,action,expires_at,state,reviewed_by)
		VALUES('approval','delegation','machine',1,1,1,'desktop',100,'approved','owner');
		INSERT INTO organization_grants
		(id,token_hash,organization_id,machine_id,audience,subject_account,subject_device,action,revision,machine_version,expires_at,access_request_id)
		VALUES('delegated',X'02','org','machine','host','tech','device','desktop',1,1,100,'approval');`); err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(t.TempDir(), "snapshot.db")
	if err := Backup(ctx, root, snapshot, verify); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	destination := t.TempDir()
	if err := Restore(ctx, destination, snapshot, verify); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(snapshot)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("restore changed source snapshot (%v)", err)
	}
	restored, err := Open(ctx, destination, false)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var revoked bool
	err = restored.QueryRow(`SELECT EXISTS(
		SELECT 1 FROM organization_grants g JOIN organization_access_requests p ON p.id=g.access_request_id
		JOIN organization_delegations d ON d.id=p.delegation_id
		WHERE g.id='delegated' AND g.revoked_at IS NOT NULL AND p.state='revoked' AND d.revoked_at IS NOT NULL),
		EXISTS(SELECT 1 FROM organization_grants WHERE id='legacy' AND revoked_at IS NULL)`).Scan(&revoked, &legacy)
	if err != nil || !revoked || !legacy {
		t.Fatalf("restored delegation revoked=%t legacy preserved=%t (%v)", revoked, legacy, err)
	}
}
