package store

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"testing"
)

func TestSessionNotesUpgradeFrom36(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	old, err := sql.Open("sqlite", filepath.Join(root, DatabaseName))
	if err != nil {
		t.Fatal(err)
	}
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil || len(files) < 37 || files[36] != "migrations/037_session_notes.sql" {
		t.Fatalf("migration order: %v, %v", files, err)
	}
	for _, name := range files[:36] {
		ddl, err := migrations.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := old.Exec(string(ddl)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := old.Exec(`INSERT INTO meta VALUES('schema_version','36');
		INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at)
			VALUES('owner','owner','Synthetic owner','synthetic',1,1)`); err != nil {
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
	var version, notes int
	var owner string
	if err := db.QueryRow(`SELECT value,(SELECT count(*) FROM session_notes),(SELECT username FROM accounts WHERE id='owner')
		FROM meta WHERE key='schema_version'`).Scan(&version, &notes, &owner); err != nil || version != len(files) || notes != 0 || owner != "owner" {
		t.Fatalf("upgraded to %d, %d notes, owner %q: %v", version, notes, owner, err)
	}
}
