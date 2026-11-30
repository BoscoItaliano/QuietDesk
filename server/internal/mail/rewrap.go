package mail

import (
	"context"
	"database/sql"
	"encoding/json"

	"quietdesk/server/internal/secret"
)

func Rewrap(ctx context.Context, tx *sql.Tx, current, next *secret.Cipher) error {
	cfg, _, err := readStored(ctx, tx)
	if err != nil || len(cfg.Password) == 0 {
		return err
	}
	cfg.Password, err = current.Rewrap(next, cfg.Password, smtpDomain)
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE settings SET value_json=? WHERE key='smtp'", string(encoded))
	return err
}
