package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

func Lock(directory string, exclusive bool) (*os.File, error) {
	file, err := os.OpenFile(filepath.Join(directory, ".quietdesk.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	mode := syscall.LOCK_SH
	if exclusive {
		mode = syscall.LOCK_EX
	}
	if err := syscall.Flock(int(file.Fd()), mode|syscall.LOCK_NB); err != nil {
		file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.New("data directory is in use; stop the service and retry")
		}
		return nil, fmt.Errorf("lock data directory: %w", err)
	}
	return file, nil
}

type SnapshotVerifier func(context.Context, *sql.DB) error

// Backup opens the current schema without triggering a migration.
func Backup(ctx context.Context, directory, output string, verify SnapshotVerifier) error {
	source, err := dataPath(directory)
	if err != nil {
		return err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(output))
	if err != nil {
		return err
	}
	target, err := filepath.Abs(filepath.Join(parent, filepath.Base(output)))
	if err != nil {
		return err
	}
	if target == source || target == source+"-wal" || target == source+"-shm" || target == source+"-journal" {
		return errors.New("backup output is a live database path")
	}
	db, err := openDatabase(source, "ro")
	if err != nil {
		return err
	}
	defer db.Close()
	if err := verify(ctx, db); err != nil {
		return err
	}
	stage, err := snapshot(ctx, db, filepath.Dir(target), ".quietdesk-backup-*")
	if err != nil {
		return err
	}
	defer os.Remove(stage)
	file, err := os.Open(stage)
	if err != nil {
		return err
	}
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		return err
	}
	if err := os.Link(stage, target); err != nil {
		return fmt.Errorf("publish backup: %w", err)
	}
	if err := syncDirectory(filepath.Dir(target)); err != nil {
		return fmt.Errorf("backup was written but directory sync failed: %w", err)
	}
	return nil
}

func Restore(ctx context.Context, directory, input string, verify SnapshotVerifier) error {
	target, err := dataPath(directory)
	if err != nil {
		return err
	}
	source, err := os.Open(input)
	if err != nil {
		return err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("database snapshot must be a regular file")
	}
	stage, err := os.CreateTemp(filepath.Dir(target), ".quietdesk-restore-*")
	if err != nil {
		return err
	}
	defer os.Remove(stage.Name())
	defer os.Remove(stage.Name() + "-wal")
	defer os.Remove(stage.Name() + "-shm")
	_, copyErr := io.Copy(stage, source)
	if err := errors.Join(copyErr, stage.Sync(), stage.Close()); err != nil {
		return err
	}
	if err := verifySnapshot(ctx, stage.Name(), verify); err != nil {
		return fmt.Errorf("validate restore snapshot: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := prepareRestore(ctx, target, info); err != nil {
		return err
	}
	if err := os.Rename(stage.Name(), target); err != nil {
		return err
	}
	if err := syncDirectory(filepath.Dir(target)); err != nil {
		return fmt.Errorf("database was replaced but directory sync failed: %w", err)
	}
	return nil
}

func dataPath(directory string) (string, error) {
	directory, err := filepath.EvalSymlinks(directory)
	if err != nil {
		return "", err
	}
	return filepath.Abs(filepath.Join(directory, DatabaseName))
}

func verifySnapshot(ctx context.Context, name string, verify SnapshotVerifier) error {
	db, err := openDatabase(name, "ro")
	if err != nil {
		return err
	}
	defer db.Close()
	var result string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return errors.New("database integrity check failed")
	}
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	version, err := currentVersion(ctx, db, len(files))
	if err != nil {
		return err
	}
	if version == 0 {
		return errors.New("database snapshot is not initialized")
	}
	return verify(ctx, db)
}

func prepareRestore(ctx context.Context, target string, source os.FileInfo) error {
	if existing, err := os.Lstat(target); err == nil {
		if !existing.Mode().IsRegular() || os.SameFile(source, existing) {
			return errors.New("restore requires a separate snapshot and a regular database path")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := os.Stat(target + "-wal"); err == nil {
		db, err := openDatabase(target, "rw")
		if err != nil {
			return err
		}
		var busy, log, written int
		err = db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &log, &written)
		if err := errors.Join(err, db.Close()); err != nil {
			return fmt.Errorf("checkpoint existing database: %w", err)
		}
		if busy != 0 {
			return errors.New("existing database WAL is busy")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if err := os.Remove(target + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func syncDirectory(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}
