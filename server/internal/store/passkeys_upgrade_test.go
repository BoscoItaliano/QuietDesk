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

func TestPasskeysUpgradeFrom39AndRestore(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	old, err := openDatabase(filepath.Join(root, DatabaseName), "rwc")
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil || len(files) < 40 || files[38] != "migrations/039_integrations.sql" || files[39] != "migrations/040_passkeys.sql" {
		t.Fatalf("migration order: %v, %v", files, err)
	}
	for _, path := range files[:39] {
		ddl, err := migrations.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := old.Exec(string(ddl)); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	if err := Transaction(ctx, old, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO meta VALUES('schema_version','39');
		INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at)
			VALUES('owner','owner','Synthetic owner','synthetic',1,1);
		INSERT INTO organizations(id,name,owner_id) VALUES('org','Synthetic organization','owner');
		INSERT INTO organization_members VALUES('org','owner','member');
		INSERT INTO web_sessions(id_hash,account_id,csrf,created_at,last_seen_at,expires_at,ip,user_agent)
			VALUES(x'01','owner','fixture',1,1,100,'','');`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(ctx, root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version int
	var allowed bool
	if err := db.QueryRow(`SELECT (SELECT value FROM meta WHERE key='schema_version'),
		desktop_passkey_enabled FROM organizations WHERE id='org'`).Scan(&version, &allowed); err != nil || version != len(files) || allowed {
		t.Fatalf("upgrade version=%d passkeys=%v err=%v", version, allowed, err)
	}
	if _, err := db.Exec(`UPDATE organizations SET desktop_passkey_enabled=1 WHERE id='org';
		INSERT INTO account_passkeys(id,account_id,rp_id,credential_id,credential_json,label,created_at)
			VALUES('passkey','owner','fixture.example.test',x'01','{}','Fixture key',1);
		INSERT INTO web_passkey_challenges(session_hash,id,data_json) VALUES(x'01','challenge','{}');`); err != nil {
		t.Fatal(err)
	}
	verify := func(context.Context, *sql.DB) error { return nil } // Only a synthetic database, with no encryption keys.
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
		t.Fatalf("restore changed source snapshot: %v", err)
	}
	restored, err := Open(ctx, destination, false)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var passkeys, challenges int
	err = restored.QueryRow(`SELECT desktop_passkey_enabled,(SELECT count(*) FROM account_passkeys),
		(SELECT count(*) FROM web_passkey_challenges) FROM organizations WHERE id='org'`).Scan(&allowed, &passkeys, &challenges)
	if err != nil || !allowed || passkeys != 0 || challenges != 0 {
		t.Fatalf("restore allowed=%v credentials=%d challenges=%d err=%v", allowed, passkeys, challenges, err)
	}
}
