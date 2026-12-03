package main

import (
	"context"
	"database/sql"
	"fmt"

	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/keys"
	"quietdesk/server/internal/lines"
	"quietdesk/server/internal/mail"
	"quietdesk/server/internal/organizations"
	"quietdesk/server/internal/secret"
	"quietdesk/server/internal/store"
)

func snapshotVerifier(cipher *secret.Cipher) store.SnapshotVerifier {
	return func(ctx context.Context, db *sql.DB) error {
		ring := keys.Ring{DB: db, Cipher: cipher}
		if _, err := ring.ServerID(ctx); err != nil {
			return fmt.Errorf("load server identity: %w", err)
		}
		if err := ring.Ready(ctx); err != nil {
			return fmt.Errorf("snapshot does not match the supplied master key: %w", err)
		}
		return nil
	}
}

func rewrap(ctx context.Context, db *sql.DB, current *secret.Cipher, newKeyFile string) error {
	next, err := secret.Load(newKeyFile)
	if err != nil {
		return err
	}
	if err := (keys.Ring{DB: db, Cipher: next}).Ready(ctx); err == nil {
		return nil
	}
	if err := (keys.Ring{DB: db, Cipher: current}).Ready(ctx); err != nil {
		return fmt.Errorf("database does not match the supplied master key: %w", err)
	}
	return store.Transaction(ctx, db, func(tx *sql.Tx) error {
		for _, wrap := range []func(context.Context, *sql.Tx, *secret.Cipher, *secret.Cipher) error{
			keys.Rewrap, accounts.Rewrap, lines.Rewrap, mail.Rewrap, rewrapOperationsSecrets, organizations.RewrapWebhooks, organizations.RewrapArchive,
		} {
			if err := wrap(ctx, tx, current, next); err != nil {
				return err
			}
		}
		return nil
	})
}

func rewrapOperationsSecrets(ctx context.Context, tx *sql.Tx, current, next *secret.Cipher) error {
	if err := secret.RewrapColumn(ctx, tx, current, next, "reports", "note", "id", "''",
		func(id, _ string) []byte { return secret.AbuseReportAAD(id) }); err != nil {
		return err
	}
	if err := secret.RewrapColumn(ctx, tx, current, next, "relay_nodes", "usage_key_ciphertext", "id", "''",
		func(id, _ string) []byte { return secret.RelayUsageKeyAAD(id) }); err != nil {
		return err
	}
	return secret.RewrapColumn(ctx, tx, current, next, "assist_sessions", "handoff", "invite", "''",
		func(invite, _ string) []byte { return secret.AssistHandoffAAD(invite) })
}
