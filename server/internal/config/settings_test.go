package config

import (
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/store"
)

func TestSettingsUpdateValidatesBeforePersisting(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := Update(ctx, db, func(s *Settings) error {
		s.Policy.CertTTL = 2 * 24 * 60 * 60
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := Update(ctx, db, func(s *Settings) error {
		s.Policy.CertTTL = 30
		return nil
	}); err == nil {
		t.Fatal("accepted out-of-range certificate lifetime")
	}
	settings, err := Read(ctx, db)
	if err != nil || settings.Policy.CertTTL != 2*24*60*60 || settings.Registration != wire.RegistrationClosed {
		t.Fatalf("read persisted settings: %v", err)
	}
}
