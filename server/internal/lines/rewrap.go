package lines

import (
	"context"
	"database/sql"

	"quietdesk/server/internal/secret"
)

func Rewrap(ctx context.Context, tx *sql.Tx, current, next *secret.Cipher) error {
	if err := secret.RewrapColumn(ctx, tx, current, next, "hs_instances", "api_key", "id", "''",
		func(id, _ string) []byte { return instanceAAD(id) }); err != nil {
		return err
	}
	if err := secret.RewrapColumn(ctx, tx, current, next, "account_lines", "secret", "account_id", "id", personalAAD); err != nil {
		return err
	}
	return secret.RewrapColumn(ctx, tx, current, next, "account_relay_configs", "access_key", "account_id", "id", relayConfigAAD)
}
