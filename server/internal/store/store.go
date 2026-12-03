package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	_ "modernc.org/sqlite"
)

const DatabaseName = "quietdesk.db"

//go:embed migrations/*.sql
var migrations embed.FS

type DBTX interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func Open(ctx context.Context, directory string, initialize bool) (*sql.DB, error) {
	file, err := filepath.Abs(filepath.Join(directory, DatabaseName))
	if err != nil {
		return nil, err
	}
	if initialize {
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			return nil, err
		}
		created, err := os.OpenFile(file, os.O_RDWR|os.O_CREATE, 0600)
		if err != nil {
			return nil, err
		}
		if err := created.Close(); err != nil {
			return nil, err
		}
	}
	info, err := os.Stat(file)
	if err != nil {
		return nil, fmt.Errorf("open account database: %w", err)
	}
	db, err := openDatabase(file, "rw", "journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	if err := migrate(ctx, db, file, info.Size() > 0); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate account database: %w", err)
	}
	return db, nil
}

func openDatabase(file, mode string, extraPragmas ...string) (*sql.DB, error) {
	dsn := url.URL{Scheme: "file", Path: file, RawQuery: url.Values{
		"mode": {mode}, "_txlock": {"immediate"},
		"_pragma": append([]string{"busy_timeout(5000)", "foreign_keys(ON)"}, extraPragmas...),
	}.Encode()}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	return db, nil
}

func Transaction(ctx context.Context, db *sql.DB, change func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := change(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func currentVersion(ctx context.Context, db DBTX, latest int) (int, error) {
	var hasMeta bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='meta')`).Scan(&hasMeta)
	if err != nil || !hasMeta {
		return 0, err
	}
	var version int
	err = db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='schema_version'`).Scan(&version)
	if err == nil && (version < 0 || version > latest) {
		return 0, errors.New("unsupported database schema version")
	}
	return version, err
}

func migrate(ctx context.Context, db *sql.DB, path string, existing bool) error {
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	current, err := currentVersion(ctx, db, len(files))
	if err != nil {
		return err
	}
	if current == len(files) {
		return nil
	}
	if existing {
		if err := backup(ctx, db, path, time.Now()); err != nil {
			return err
		}
	}
	return Transaction(ctx, db, func(tx *sql.Tx) error {
		current, err := currentVersion(ctx, tx, len(files))
		if err != nil {
			return err
		}
		for index, name := range files[current:] {
			script, err := migrations.ReadFile(name)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, string(script)); err != nil {
				return fmt.Errorf("apply %s: %w", name, err)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES ('schema_version', ?)
				ON CONFLICT (key) DO UPDATE SET value=excluded.value`, strconv.Itoa(current+index+1)); err != nil {
				return err
			}
		}
		return nil
	})
}

func backup(ctx context.Context, db *sql.DB, path string, now time.Time) error {
	_, err := snapshot(ctx, db, filepath.Dir(path), filepath.Base(path)+".backup-"+now.UTC().Format("20060102T150405Z")+"-*")
	return err
}

func snapshot(ctx context.Context, db *sql.DB, directory, pattern string) (string, error) {
	file, err := os.CreateTemp(directory, pattern)
	if err != nil {
		return "", err
	}
	name := file.Name()
	if err := file.Close(); err != nil {
		os.Remove(name)
		return "", err
	}
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, name); err != nil {
		os.Remove(name)
		return "", fmt.Errorf("back up account database: %w", err)
	}
	if err := stripArchiveSnapshot(ctx, name); err != nil {
		os.Remove(name)
		return "", fmt.Errorf("exclude organization archives from backup: %w", err)
	}
	return name, nil
}
