package store

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"testing"
)

func TestManagedHealthMigrationFromSchema30(t *testing.T) {
	ctx := t.Context()
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 31 {
		t.Skip("migration 031 is supplied by the organization access approvals branch")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, DatabaseName)
	db, err := openDatabase(path, "rwc")
	if err != nil {
		t.Fatal(err)
	}
	err = Transaction(ctx, db, func(tx *sql.Tx) error {
		for _, file := range files[:30] {
			sqlText, err := migrations.ReadFile(file)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, string(sqlText)); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO meta VALUES('schema_version',30);
			INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at)
				VALUES('owner','owner','Owner','synthetic',1,1);
			INSERT INTO organizations(id,name,owner_id) VALUES('org','Organization','owner');
			INSERT INTO organization_members VALUES('org','owner','member');`)
		return err
	})
	if closeErr := db.Close(); err != nil || closeErr != nil {
		t.Fatalf("prepare schema 30: %v, %v", err, closeErr)
	}
	first, err := Open(ctx, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	first.Close()
	reopened, err := Open(ctx, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var version, owners, health, accessMigration int
	err = reopened.QueryRow(`SELECT (SELECT value FROM meta WHERE key='schema_version'),
		(SELECT COUNT(*) FROM organizations WHERE id='org' AND owner_id='owner'),
		(SELECT COUNT(*) FROM organization_machine_health),
		(SELECT COUNT(*) FROM sqlite_schema WHERE name='organization_access_requests')`).Scan(&version, &owners, &health, &accessMigration)
	if err != nil || version != len(files) || owners != 1 || health != 0 || accessMigration != 1 {
		t.Fatalf("schema=%d orgs=%d health=%d access migration=%d: %v", version, owners, health, accessMigration, err)
	}
	backups, err := filepath.Glob(path + ".backup-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected one pre-upgrade database backup: %v, %v", backups, err)
	}
}
