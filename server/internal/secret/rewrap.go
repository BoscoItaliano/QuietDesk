package secret

import (
	"context"
	"database/sql"
	"fmt"
)

func (c *Cipher) Rewrap(next *Cipher, sealed, aad []byte) ([]byte, error) {
	plaintext, err := c.Open(sealed, aad)
	if err != nil {
		return nil, err
	}
	defer clear(plaintext)
	return next.Seal(plaintext, aad), nil
}

// RewrapColumn operates on compile-time SQL field names from the owning package.
func RewrapColumn(ctx context.Context, tx *sql.Tx, current, next *Cipher, table, column, id, scope string,
	aad func(string, string) []byte) error {
	const batchSize = 128
	query := fmt.Sprintf("SELECT rowid,%s,%s,%s FROM %s WHERE %s IS NOT NULL AND (? IS NULL OR rowid>?) ORDER BY rowid LIMIT %d",
		id, scope, column, table, column, batchSize)
	update := fmt.Sprintf("UPDATE %s SET %s=? WHERE rowid=?", table, column)
	type entry struct {
		rowid      int64
		ciphertext []byte
		id, scope  string
	}
	var after any
	for {
		rows, err := tx.QueryContext(ctx, query, after, after)
		if err != nil {
			return err
		}
		batch := make([]entry, 0, batchSize)
		for rows.Next() {
			var item entry
			if err := rows.Scan(&item.rowid, &item.id, &item.scope, &item.ciphertext); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, item)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for _, item := range batch {
			replacement, err := current.Rewrap(next, item.ciphertext, aad(item.id, item.scope))
			if err != nil {
				return fmt.Errorf("rewrap %s.%s: %w", table, column, err)
			}
			if _, err := tx.ExecContext(ctx, update, replacement, item.rowid); err != nil {
				return err
			}
			after = item.rowid
		}
		if len(batch) < batchSize {
			return nil
		}
	}
}
