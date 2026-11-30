package accounts

import (
	"context"
	"database/sql"

	"quietdesk/server/internal/mail"
	"quietdesk/server/internal/secret"
)

func Rewrap(ctx context.Context, tx *sql.Tx, current, next *secret.Cipher) error {
	if err := secret.RewrapColumn(ctx, tx, current, next, "accounts", "totp_secret", "id", "''",
		func(id, _ string) []byte { return totpDomain(id) }); err != nil {
		return err
	}
	return secret.RewrapColumn(ctx, tx, current, next, "email_codes", "code_hash", "id", "purpose",
		func(id, purpose string) []byte { return emailDomain(id, mail.Purpose(purpose)) })
}
