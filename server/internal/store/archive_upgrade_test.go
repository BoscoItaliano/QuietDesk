package store

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"testing"
)

func TestOrganizationArchiveFreshAndUpgradeFrom033(t *testing.T) {
	ctx := t.Context()
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 34 || files[32] != "migrations/033_managed_updates.sql" ||
		files[33] != "migrations/034_organization_event_archive.sql" {
		t.Fatalf("expected managed update and archive migrations at schema positions 33 and 34: %v", files)
	}
	check := func(t *testing.T, db *sql.DB) {
		t.Helper()
		var version, items int
		err := db.QueryRow(`SELECT (SELECT value FROM meta WHERE key='schema_version'),
			(SELECT COUNT(*) FROM organization_event_archive)`).Scan(&version, &items)
		if err != nil || version != len(files) || items != 0 {
			t.Fatalf("schema=%d archive items=%d: %v", version, items, err)
		}
	}
	t.Run("empty", func(t *testing.T) {
		db, err := Open(t.Context(), t.TempDir(), true)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		check(t, db)
	})
	t.Run("from-033", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, DatabaseName)
		db, err := openDatabase(path, "rwc")
		if err != nil {
			t.Fatal(err)
		}
		err = Transaction(ctx, db, func(tx *sql.Tx) error {
			for _, file := range files[:33] {
				script, err := migrations.ReadFile(file)
				if err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, string(script)); err != nil {
					return err
				}
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO meta VALUES('schema_version',33);
				INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at)
					VALUES('owner','owner','Owner','synthetic',1,1);
				INSERT INTO organizations(id,name,owner_id) VALUES('org','Organization','owner');
				INSERT INTO organization_members VALUES('org','owner','member');
				INSERT INTO organization_update_rollouts(id,organization_id,group_id,version,sha256,signer,starts_at,ends_at,request_hash)
					VALUES('rollout','org','group','0.0.1','synthetic','synthetic',1,2,'synthetic');`)
			return err
		})
		if closeErr := db.Close(); err != nil || closeErr != nil {
			t.Fatalf("prepare schema 33: %v, %v", err, closeErr)
		}
		upgraded, err := Open(ctx, dir, false)
		if err != nil {
			t.Fatal(err)
		}
		defer upgraded.Close()
		check(t, upgraded)
		var version string
		if err := upgraded.QueryRow("SELECT version FROM organization_update_rollouts WHERE id='rollout'").Scan(&version); err != nil || version != "0.0.1" {
			t.Fatalf("schema 33 rollout did not survive: %q, %v", version, err)
		}
		backups, err := filepath.Glob(path + ".backup-*")
		if err != nil || len(backups) != 1 {
			t.Fatalf("expected one pre-upgrade snapshot: %v, %v", backups, err)
		}
	})
}
