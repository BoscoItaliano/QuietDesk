package store

import (
	"context"
	"database/sql"
	"errors"
)

func stripArchiveSnapshot(ctx context.Context, name string) (err error) {
	db, err := openDatabase(name, "rw", "journal_mode(DELETE)", "secure_delete(ON)")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	return Transaction(ctx, db, func(tx *sql.Tx) error {
		return stripArchive(ctx, tx)
	})
}

func stripArchive(ctx context.Context, tx *sql.Tx) error {
	var exists bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM sqlite_schema WHERE type='table' AND name='organization_event_archive')`).Scan(&exists)
	if err != nil || !exists {
		return err
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM organization_event_archive")
	return err
}

// A restored browser form may still reference a live grant from the snapshot.
func invalidateRestoredArchiveForms(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO meta(key,value)
		VALUES('organization_archive_restored_at',CAST(unixepoch() AS TEXT))
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`)
	return err
}
