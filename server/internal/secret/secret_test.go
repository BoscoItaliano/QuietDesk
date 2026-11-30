package secret

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestMasterKeyAndAuthenticatedCiphertext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master")
	var key [32]byte
	rand.Read(key[:])
	if err := os.WriteFile(path, []byte(hex.EncodeToString(key[:])+"\n"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("accepted master key readable by the group")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	cipher, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	plain := []byte("synthetic data")
	label := []byte("certificate key")
	sealed := cipher.Seal(plain, label)
	opened, err := cipher.Open(sealed, label)
	if err != nil || !bytes.Equal(opened, plain) {
		t.Fatalf("decryption failed: %v", err)
	}
	if _, err := cipher.Open(sealed, []byte("other record")); err == nil {
		t.Fatal("ciphertext accepted for another record")
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := cipher.Open(sealed, label); err == nil {
		t.Fatal("accepted modified ciphertext")
	}
}
