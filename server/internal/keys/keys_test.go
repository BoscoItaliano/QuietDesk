package keys

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/secret"
	"quietdesk/server/internal/store"
)

func TestRotationKeepsPriorCertificateVerifiable(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cipher, err := secret.New([32]byte{1})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1700000000, 0)
	ring := Ring{DB: db, Cipher: cipher, Clock: clock.Func(func() time.Time { return now })}
	id, err := ring.Initialize(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if repeated, err := ring.Initialize(ctx); err != nil || repeated != id {
		t.Fatal("repeated init changed server identity")
	}
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	exp := now.Add(24 * time.Hour)
	claims := wire.Certificate{
		Version: 1, Issuer: id, AccountID: "00000000-0000-4000-8000-000000000001",
		DeviceUUID: "00000000-0000-4000-8000-000000000002", NID: 123456789,
		Name: "Synthetic Device", Platform: "macos", SignPub: wire.EncodeB64U(pub),
		IssuedAt: now.Unix(), ExpiresAt: exp.Unix(),
	}
	issued := func(ctx context.Context) string {
		t.Helper()
		var cert string
		err := store.Transaction(ctx, db, func(tx *sql.Tx) error {
			var err error
			cert, err = ring.SignCertificate(ctx, tx, claims)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return cert
	}
	previous := issued(ctx)
	newID, err := ring.Rotate(ctx, Certificate)
	if err != nil {
		t.Fatal(err)
	}
	current := issued(ctx)
	certs, tickets, err := ring.PublicKeys(ctx)
	if err != nil || len(certs) != 2 || len(tickets) != 1 {
		t.Fatalf("rotation exposed %d certificate and %d relay keys: %v", len(certs), len(tickets), err)
	}
	publicKeys := make(map[string]ed25519.PublicKey)
	for _, key := range certs {
		publicKeys[key.KID], err = key.PublicKey()
		if err != nil {
			t.Fatal(err)
		}
	}
	if old, err := wire.VerifyCertificate(previous, publicKeys, id, now); err != nil || old.KID == newID {
		t.Fatalf("previous certificate lost verification: %v", err)
	}
	if newClaims, err := wire.VerifyCertificate(current, publicKeys, id, now); err != nil || newClaims.KID != newID {
		t.Fatalf("new certificate did not use the rotated key: %v", err)
	}
	now = exp.Add(wire.CertificateClockTolerance + time.Second)
	certs, _, err = ring.PublicKeys(ctx)
	if err != nil || len(certs) != 1 || certs[0].KID != newID {
		t.Fatalf("previous certificate key did not retire: %v", err)
	}
	wrongCipher, err := secret.New([32]byte{2})
	if err != nil {
		t.Fatal(err)
	}
	ring.Cipher = wrongCipher
	if err := ring.Ready(ctx); err == nil {
		t.Fatal("wrong master key passed readiness")
	}
}
