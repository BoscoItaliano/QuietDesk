package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quietdesk/server/internal/keys"
	"quietdesk/server/internal/secret"
	"quietdesk/server/internal/store"
)

func TestOnlineBackupAndOfflineRestoreProtectCurrentState(t *testing.T) {
	ctx := t.Context()
	dir, key, _ := opsFiles(t)
	backup := filepath.Join(dir, "backup.sqlite")
	ops(t, ctx, dir, key, "init")

	db, err := store.Open(ctx, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := store.Lock(dir, false)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO settings VALUES('fixture','before')"); err != nil {
		t.Fatal(err)
	}
	ops(t, ctx, dir, key, "init")
	ops(t, ctx, dir, key, "backup", "--out", backup)
	info, err := os.Stat(backup)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("backup did not use private permissions")
	}
	if err := runOps(ctx, dir, key, "backup", "--out", backup); err == nil {
		t.Fatal("backup replaced an existing snapshot")
	}
	if _, err := db.ExecContext(ctx, "UPDATE settings SET value_json='after' WHERE key='fixture'"); err != nil {
		t.Fatal(err)
	}
	if err := runOps(ctx, dir, key, "restore", "--in", backup); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("restore while serving returned %v", err)
	}
	if err := runOps(ctx, dir, key, "keys rewrap", "--new-master-key-file", key); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("rewrap while serving returned %v", err)
	}
	db.Close()
	lock.Close()

	wrong := writeOpsKey(t, filepath.Join(dir, "wrong.key"))
	if err := runOps(ctx, dir, wrong, "restore", "--in", backup); err == nil || !strings.Contains(err.Error(), "master key") {
		t.Fatalf("restore with mismatched key returned %v", err)
	}
	assertOpsSetting(t, dir, "after")
	ops(t, ctx, dir, key, "restore", "--in", backup)
	assertOpsSetting(t, dir, "before")
}

func TestRewrapRollsBackAllFieldsAndCanBeRetried(t *testing.T) {
	ctx := t.Context()
	dir, oldFile, old := opsFiles(t)
	newFile := writeOpsKey(t, filepath.Join(dir, "next.key"))
	next, err := secret.Load(newFile)
	if err != nil {
		t.Fatal(err)
	}
	ops(t, ctx, dir, oldFile, "init")
	ops(t, ctx, dir, oldFile, "keys rotate", "--kind", "cert")
	db, err := store.Open(ctx, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	type fixture struct {
		insert, selectSQL, aad, data string
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO assist_invites(id,code_digest,issued_by_guest,state,expires_at)
		VALUES ('invite',X'001122',1,'approved',2000)`); err != nil {
		t.Fatal(err)
	}
	cases := []fixture{
		{"INSERT INTO accounts (id,username,display_name,password_hash,created_at,updated_at,totp_secret) VALUES ('owner','fixture','Fixture','x',0,0,?)",
			"SELECT totp_secret FROM accounts WHERE id='owner'", "QuietDesk TOTP owner", "test-totp"},
		{"INSERT INTO email_codes(id,email,purpose,expires_at,code_hash) VALUES ('email','ops@example.test','register',4000,?)",
			"SELECT code_hash FROM email_codes WHERE id='email'", "QuietDesk email code register email", "test-email"},
		{"INSERT INTO hs_instances (id,name,control_url,max_accounts,max_nodes,api_key) VALUES ('hs','Test','https://network.example.test',10,10,?)",
			"SELECT api_key FROM hs_instances WHERE id='hs'", "headscale:hs", "test-hs"},
		{"INSERT INTO account_lines (id,account_id,kind,name,control_url,enrollment,secret) VALUES ('personal','owner','headscale','Fixture','https://personal.example.test','managed',?)",
			"SELECT secret FROM account_lines WHERE id='personal'", "personal-line:owner:personal", "test-line"},
		{"INSERT INTO account_relay_configs (id,account_id,name,address,access_key) VALUES ('relay','owner','Fixture','tls://relay.example.test:7443',?)",
			"SELECT access_key FROM account_relay_configs WHERE id='relay'", "account-relay:owner:relay", "test-relay"},
		{"INSERT INTO reports(id,reporter_account,reporter_device,target_account,target_device,target_nid,session_id,reason,created_at,note) VALUES ('note','owner','reporter','owner','target',100000001,'fixture','other',1,?)",
			"SELECT note FROM reports WHERE id='note'", string(secret.AbuseReportAAD("note")), "test-report"},
		{"INSERT INTO relay_nodes(id,name,address,usage_key_ciphertext) VALUES ('usage-node','Fixture','tls://usage.example.test:7443',?)",
			"SELECT usage_key_ciphertext FROM relay_nodes WHERE id='usage-node'", string(secret.RelayUsageKeyAAD("usage-node")), strings.Repeat("a", 32)},
		{"INSERT INTO assist_sessions(invite,id,permission,handoff) VALUES ('invite','session','view',?)",
			"SELECT handoff FROM assist_sessions WHERE invite='invite'", string(secret.AssistHandoffAAD("invite")), "test-handoff"},
	}
	for _, c := range cases {
		if _, err := db.ExecContext(ctx, c.insert, old.Seal([]byte(c.data), []byte(c.aad))); err != nil {
			t.Fatal(err)
		}
	}
	interrupt, cancel := context.WithCancel(ctx)
	if err := store.Transaction(interrupt, db, func(tx *sql.Tx) error {
		if err := keys.Rewrap(interrupt, tx, old, next); err != nil {
			return err
		}
		cancel()
		return interrupt.Err()
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected a cancelled rewrap transaction, got %v", err)
	}
	cancel()
	if err := (keys.Ring{DB: db, Cipher: old}).Ready(ctx); err != nil {
		t.Fatalf("cancelled transaction changed the signing keys: %v", err)
	}
	smtpAAD := []byte("QuietDesk server SMTP password v1")
	encoded, err := json.Marshal(map[string][]byte{"password": old.Seal([]byte("test-smtp"), smtpAAD)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO settings VALUES('smtp','{\"password\":\"AA==\"}')"); err != nil {
		t.Fatal(err)
	}
	if err := runOps(ctx, dir, oldFile, "keys rewrap", "--new-master-key-file", newFile); err == nil {
		t.Fatal("rewrap accepted corrupt ciphertext after earlier writes")
	}
	if err := (keys.Ring{DB: db, Cipher: old}).Ready(ctx); err != nil {
		t.Fatalf("interrupted transaction failed to preserve current signing key: %v", err)
	}
	for _, c := range cases {
		assertOpsSecret(t, db, c.selectSQL, c.aad, c.data, old, next)
	}
	if _, err := db.ExecContext(ctx, "UPDATE settings SET value_json=? WHERE key='smtp'", string(encoded)); err != nil {
		t.Fatal(err)
	}
	ops(t, ctx, dir, oldFile, "keys rewrap", "--new-master-key-file", newFile)
	ops(t, ctx, dir, oldFile, "keys rewrap", "--new-master-key-file", newFile)
	ops(t, ctx, dir, newFile, "keys list")
	if err := runOps(ctx, dir, oldFile, "keys list"); err == nil || !strings.Contains(err.Error(), "signing key") {
		t.Fatalf("old key still opened the database: %v", err)
	}
	if err := runOps(ctx, dir, oldFile, "serve", "--behind-proxy", "--public-url", "https://account.example.test"); err == nil ||
		!strings.Contains(err.Error(), "signing key") {
		t.Fatalf("server start did not clearly reject the old master key: %v", err)
	}
	for _, c := range cases {
		assertOpsSecret(t, db, c.selectSQL, c.aad, c.data, next, old)
	}
	var stored string
	if err := db.QueryRowContext(ctx, "SELECT value_json FROM settings WHERE key='smtp'").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	var smtp struct{ Password []byte }
	if err := json.Unmarshal([]byte(stored), &smtp); err != nil {
		t.Fatal(err)
	}
	assertWrap(t, smtp.Password, smtpAAD, "test-smtp", next, old)
	rows, err := db.QueryContext(ctx, "SELECT kid,kind,private FROM signing_keys WHERE retired_at IS NOT NULL")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatal("retired signing key missing after rewrap")
	}
	var kid, kind string
	var sealed []byte
	if err := rows.Scan(&kid, &kind, &sealed); err != nil {
		t.Fatal(err)
	}
	aad := []byte("QuietDesk server signing seed v1\n" + kind + "/" + kid)
	seed, err := next.Open(sealed, aad)
	if err != nil || len(seed) != 32 {
		t.Fatal("retired signing key was not rewrapped")
	}
	assertWrap(t, sealed, aad, string(seed), next, old)
}

func assertOpsSecret(t *testing.T, db *sql.DB,
	query, aad, expected string, valid, invalid *secret.Cipher) {
	t.Helper()
	var sealed []byte
	if err := db.QueryRowContext(t.Context(), query).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	assertWrap(t, sealed, []byte(aad), expected, valid, invalid)
}

func assertWrap(t *testing.T, sealed, aad []byte, expected string, valid, invalid *secret.Cipher) {
	t.Helper()
	plain, err := valid.Open(sealed, aad)
	if err != nil || string(plain) != expected {
		t.Fatal("expected key did not decrypt original data")
	}
	if _, err := invalid.Open(sealed, aad); err == nil {
		t.Fatal("previous key could still decrypt changed data")
	}
}

func assertOpsSetting(t *testing.T, dir, expected string) {
	t.Helper()
	db, err := store.Open(t.Context(), dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var value string
	if err := db.QueryRowContext(t.Context(), "SELECT value_json FROM settings WHERE key='fixture'").Scan(&value); err != nil || value != expected {
		t.Fatalf("setting = %q, want %q: %v", value, expected, err)
	}
}

func opsFiles(t *testing.T) (string, string, *secret.Cipher) {
	t.Helper()
	directory := t.TempDir()
	path := writeOpsKey(t, filepath.Join(directory, "master.key"))
	cipher, err := secret.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return directory, path, cipher
}

func writeOpsKey(t *testing.T, path string) string {
	t.Helper()
	var key [32]byte
	rand.Read(key[:])
	defer clear(key[:])
	if err := os.WriteFile(path, []byte(hex.EncodeToString(key[:])), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func ops(t *testing.T, ctx context.Context, dir, key, command string, flags ...string) {
	t.Helper()
	if err := runOps(ctx, dir, key, command, flags...); err != nil {
		t.Fatalf("%s: %v", command, err)
	}
}

func runOps(ctx context.Context, dir, key, command string, flags ...string) error {
	args := append(strings.Fields(command), "--data-dir", dir, "--master-key-file", key)
	return run(ctx, append(args, flags...), strings.NewReader(""), io.Discard, io.Discard)
}
