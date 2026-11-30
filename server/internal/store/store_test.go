package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenMigratesEmptyDatabase(t *testing.T) {
	database, err := Open(t.Context(), t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	var version int
	if err := database.QueryRow(`SELECT value FROM meta WHERE key='schema_version'`).Scan(&version); err != nil || version < 1 {
		t.Fatalf("database schema version = %d, %v", version, err)
	}
	var journalMode string
	if err := database.QueryRow(`PRAGMA journal_mode`).Scan(&journalMode); err != nil || journalMode != "wal" {
		t.Fatalf("journal mode = %s, %v", journalMode, err)
	}
	if _, err := database.Exec(`INSERT INTO web_links (token_hash, account_id, expires_at) VALUES (X'00', 'missing', 1)`); err == nil {
		t.Fatal("allowed a web link to a missing account")
	}
}

func TestMigrationBacksUpCommittedWALBeforeDDL(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, DatabaseName)
	source, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if _, err := source.Exec(`PRAGMA journal_mode=WAL; CREATE TABLE fixture (id INTEGER); INSERT INTO fixture VALUES (42)`); err != nil {
		t.Fatal(err)
	}
	database, err := Open(t.Context(), directory, false)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	backups, err := filepath.Glob(path + ".backup-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("want one pre-migration backup, found %d: %v", len(backups), err)
	}
	info, err := os.Stat(backups[0])
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("backup should be private")
	}
	backup, err := sql.Open("sqlite", backups[0])
	if err != nil {
		t.Fatal(err)
	}
	defer backup.Close()
	var id int
	if err := backup.QueryRow(`SELECT id FROM fixture`).Scan(&id); err != nil || id != 42 {
		t.Fatalf("backup omitted committed row: %d, %v", id, err)
	}
	var hasMeta bool
	if err := backup.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='meta')`).Scan(&hasMeta); err != nil || hasMeta {
		t.Fatalf("backup contains migrated schema: %v, %v", hasMeta, err)
	}
}
