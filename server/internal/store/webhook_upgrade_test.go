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

func TestWebhookMigrationUpgradesAndRestoresSchema28Snapshot(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, DatabaseName)
	db, err := openDatabase(path, "rwc")
	if err != nil {
		t.Fatal(err)
	}
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	err = Transaction(ctx, db, func(tx *sql.Tx) error {
		for _, file := range files[:helpdeskSchemaVersion] {
			code, err := migrations.ReadFile(file)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, string(code)); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO meta VALUES('schema_version',28);
			INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at)
				VALUES('owner','owner','Owner','synthetic',1,1);
			INSERT INTO organizations(id,name,owner_id) VALUES('org','Organization','owner');
			INSERT INTO organization_members VALUES('org','owner','member');
			INSERT INTO helpdesk_tickets(id,organization_id,requester,subject,created_at,sla_seconds,due_at)
				VALUES('ticket','org','owner','Synthetic',1,60,61);
			INSERT INTO organization_management_tokens(id,organization_id,account_id,token_hash,scope,expires_at)
				VALUES('mgmt','org','owner',x'01','audit:export',unixepoch()+600)`)
		return err
	})
	if closeErr := db.Close(); err != nil || closeErr != nil {
		t.Fatalf("prepare v28: %v, %v", err, closeErr)
	}
	upgraded, err := Open(ctx, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	assertState := func(db *sql.DB, revoked bool) {
		t.Helper()
		version, err := currentVersion(ctx, db, len(files))
		if err != nil || version != organizationWebhookSchemaVersion {
			t.Fatalf("expected schema 29, got %d, %v", version, err)
		}
		var ticket string
		var gotRevoked bool
		var deliveries int
		if err := db.QueryRow(`SELECT (SELECT subject FROM helpdesk_tickets WHERE id='ticket'),
			(SELECT revoked_at IS NOT NULL FROM organization_management_tokens WHERE id='mgmt'),
			(SELECT count(*) FROM organization_webhook_deliveries)`).Scan(&ticket, &gotRevoked, &deliveries); err != nil ||
			ticket != "Synthetic" || gotRevoked != revoked || deliveries != 0 {
			t.Fatalf("ticket=%q revoked=%t deliveries=%d: %v", ticket, gotRevoked, deliveries, err)
		}
	}
	assertState(upgraded, false)

	backups, err := filepath.Glob(path + ".backup-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected one v28 backup: %v", err)
	}
	before, err := os.ReadFile(backups[0])
	if err != nil {
		t.Fatal(err)
	}
	recovery := t.TempDir()
	if err := Restore(ctx, recovery, backups[0], func(ctx context.Context, snapshot *sql.DB) error {
		v, err := currentVersion(ctx, snapshot, helpdeskSchemaVersion)
		if err != nil || v != helpdeskSchemaVersion {
			t.Fatalf("snapshot must remain compatible with v28: %d, %v", v, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(backups[0])
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("restore changed pre-upgrade snapshot: %v", err)
	}
	reopened, err := Open(ctx, recovery, false)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	assertState(reopened, true)
}
