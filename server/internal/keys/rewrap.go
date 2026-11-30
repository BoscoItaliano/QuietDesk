package keys

import (
	"context"
	"database/sql"

	"quietdesk/server/internal/secret"
)

func Rewrap(ctx context.Context, tx *sql.Tx, current, next *secret.Cipher) error {
	return secret.RewrapColumn(ctx, tx, current, next, "signing_keys", "private", "kid", "kind",
		func(kid, kind string) []byte { return domain(Kind(kind), kid) })
}
