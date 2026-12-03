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

func TestIntegrationsUpgradeFrom38AndRestore(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	old, err := sql.Open("sqlite", filepath.Join(root, DatabaseName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { old.Close() })
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil || len(files) < 39 || files[37] != "migrations/038_support_booking.sql" || files[38] != "migrations/039_integrations.sql" {
		t.Fatalf("migration order: %v, %v", files, err)
	}
	for _, name := range files[:38] {
		ddl, err := migrations.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := old.Exec(string(ddl)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := old.Exec(`INSERT INTO meta VALUES('schema_version','38');
		INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at)
			VALUES('owner','owner','Synthetic owner','synthetic',1,1);
		INSERT INTO organizations(id,name,owner_id) VALUES('org','Synthetic organization','owner');
		INSERT INTO organization_members VALUES('org','owner','member');
		INSERT INTO managed_machines(id,account_id,sign_pub,state) VALUES('machine','owner',x'01','bound');
		INSERT INTO organization_machines(machine_id,organization_id,custodian_id) VALUES('machine','org','owner');
		INSERT INTO support_shifts(id,organization_id,machine,starts_at,ends_at,zone,capacity)
			VALUES('shift','org','machine',1,100,'UTC',1);`); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	verify := func(ctx context.Context, db *sql.DB) error {
		var check string
		if err := db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&check); err != nil {
			return err
		}
		if check != "ok" {
			t.Fatalf("snapshot quick_check: %s", check)
		}
		return nil
	}
	legacySnapshot := filepath.Join(t.TempDir(), "schema-38.db")
	if err := Backup(ctx, root, legacySnapshot, verify); err != nil {
		t.Fatal(err)
	}
	legacyDestination := t.TempDir()
	if err := Restore(ctx, legacyDestination, legacySnapshot, verify); err != nil {
		t.Fatal(err)
	}
	legacy, err := Open(ctx, legacyDestination, false)
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	var legacyVersion int
	var legacyShift string
	if err := legacy.QueryRow(`SELECT value,(SELECT id FROM support_shifts)
		FROM meta WHERE key='schema_version'`).Scan(&legacyVersion, &legacyShift); err != nil || legacyVersion != len(files) || legacyShift != "shift" {
		t.Fatalf("legacy restore migrated to %d with shift %q: %v", legacyVersion, legacyShift, err)
	}
	db, err := Open(ctx, root, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`INSERT INTO organization_integration_keys
		(id,organization_id,machine_id,account_id,token_hash,scopes,expires_at)
		VALUES('key','org','machine','owner',x'02',1,unixepoch()+90);
		INSERT INTO organization_integration_requests(id,key_id,mutation,reason,state)
		VALUES('request','key','mutation','connectivity','approved');`); err != nil {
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
		t.Fatalf("restore changed snapshot source: %v", err)
	}
	restored, err := Open(ctx, destination, false)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var version, shifts, keys, requests int
	err = restored.QueryRow(`SELECT (SELECT value FROM meta WHERE key='schema_version'),
		(SELECT count(*) FROM support_shifts WHERE id='shift'),
		(SELECT count(*) FROM organization_integration_keys),
		(SELECT count(*) FROM organization_integration_requests)`).Scan(&version, &shifts, &keys, &requests)
	if err != nil || version != len(files) || shifts != 1 || keys != 0 || requests != 0 {
		t.Fatalf("restore schema=%d shifts=%d keys=%d requests=%d err=%v", version, shifts, keys, requests, err)
	}
}
