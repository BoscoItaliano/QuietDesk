package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quietdesk/server/internal/store"
)

func TestAdminCreateAndResetReadStandardInputAndAuditBoth(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "master")
	if err := os.WriteFile(keyFile, []byte(strings.Repeat("1", 64)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	flags := []string{"--data-dir", dir, "--master-key-file", keyFile}
	if err := run(t.Context(), append([]string{"init"}, flags...), strings.NewReader(""), io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	adminFlags := append(append([]string{}, flags...), "--username", "local-admin", "--password-stdin")
	var output bytes.Buffer
	password := "synthetic admin fixture first"
	nextPassword := "synthetic admin fixture two"
	if err := run(t.Context(), append([]string{"admin", "create"}, adminFlags...),
		strings.NewReader(password+"\n"), &output, io.Discard); err != nil {
		t.Fatal(err)
	}
	accountID := strings.TrimSpace(output.String())
	if len(accountID) != 36 || strings.Contains(output.String(), password) {
		t.Fatal("admin creation returned unexpected data")
	}
	db, err := store.Open(t.Context(), dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var previousHash, role string
	if err := db.QueryRow("SELECT role,password_hash FROM accounts WHERE id=?", accountID).Scan(&role, &previousHash); err != nil {
		t.Fatal(err)
	}
	if role != "superadmin" || strings.Contains(previousHash, password) {
		t.Fatal("CLI created an unexpected account or stored its plaintext password")
	}
	if err := run(t.Context(), append([]string{"admin", "reset-password"}, adminFlags...),
		strings.NewReader(nextPassword+"\n"), &output, io.Discard); err != nil {
		t.Fatal(err)
	}
	var currentHash string
	if err := db.QueryRow("SELECT password_hash FROM accounts WHERE id=?", accountID).Scan(&currentHash); err != nil {
		t.Fatal(err)
	}
	if currentHash == previousHash || strings.Contains(currentHash, nextPassword) || strings.Contains(output.String(), nextPassword) {
		t.Fatal("CLI reset did not rotate the protected password")
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit WHERE target=? AND action IN ('admin.account.create','admin.password.reset')`,
		accountID).Scan(&count); err != nil || count != 2 {
		t.Fatalf("missing administrator audit records: %d, %v", count, err)
	}
}
