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
	return lockFile(directory, ".quietdesk.lock", exclusive, "data directory is in use; stop the service and retry")
}

// LockServer admits one serve process per local data directory while preserving online backup.
func LockServer(directory string) (*os.File, error) {
	return lockFile(directory, ".quietdesk-serve.lock", true, "an account server already owns this data directory")
}

func lockFile(directory, name string, exclusive bool, busyMessage string) (*os.File, error) {
	file, err := os.OpenFile(filepath.Join(directory, name), os.O_CREATE|os.O_RDWR, 0600)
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
			return nil, errors.New(busyMessage)
		}
		return nil, fmt.Errorf("lock data directory: %w", err)
	}
	return file, nil
}

type SnapshotVerifier func(context.Context, *sql.DB) error

const (
	organizationManagementTokenSchemaVersion = 25
	helpdeskSchemaVersion                    = 28
	organizationWebhookSchemaVersion         = 29
	organizationAccessSchemaVersion          = 31
	sessionNotesSchemaVersion                = 37
	supportBookingSchemaVersion              = 38
	integrationSchemaVersion                 = 39
	passkeySchemaVersion                     = 40
)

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
	defer os.Remove(stage.Name() + "-journal")
	_, copyErr := io.Copy(stage, source)
	if err := errors.Join(copyErr, stage.Close()); err != nil {
		return err
	}
	version, err := verifySnapshot(ctx, stage.Name(), verify)
	if err != nil {
		return fmt.Errorf("validate restore snapshot: %w", err)
	}
	if version >= organizationManagementTokenSchemaVersion {
		if err := revokeRestoredOrganizationCredentials(ctx, stage.Name(), version); err != nil {
			return fmt.Errorf("revoke restored organization credentials: %w", err)
		}
	}
	file, err := os.Open(stage.Name())
	if err != nil {
		return err
	}
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := prepareRestore(ctx, target, info); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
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

func verifySnapshot(ctx context.Context, name string, verify SnapshotVerifier) (int, error) {
	db, err := openDatabase(name, "ro")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var result string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&result); err != nil {
		return 0, err
	}
	if result != "ok" {
		return 0, errors.New("database integrity check failed")
	}
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return 0, err
	}
	version, err := currentVersion(ctx, db, len(files))
	if err != nil {
		return 0, err
	}
	if version == 0 {
		return 0, errors.New("database snapshot is not initialized")
	}
	return version, verify(ctx, db)
}

func revokeRestoredOrganizationCredentials(ctx context.Context, name string, version int) (err error) {
	db, err := openDatabase(name, "rw", "secure_delete(ON)")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()

	// Restore publishes a single file, so the update must land in that file.
	var mode string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode=DELETE").Scan(&mode); err != nil {
		return err
	}
	if mode != "delete" {
		return fmt.Errorf("unexpected restore journal mode %q", mode)
	}
	return Transaction(ctx, db, func(tx *sql.Tx) error {
		if err := stripArchive(ctx, tx); err != nil {
			return err
		}
		if err := invalidateRestoredArchiveForms(ctx, tx); err != nil {
			return err
		}
		if version >= sessionNotesSchemaVersion {
			if _, err := tx.ExecContext(ctx, "UPDATE session_notes SET state='closed',body=NULL"); err != nil {
				return err
			}
		}
		if version >= integrationSchemaVersion {
			if _, err := tx.ExecContext(ctx, "DELETE FROM organization_integration_keys"); err != nil {
				return err
			}
		}
		if version >= passkeySchemaVersion {
			if _, err := tx.ExecContext(ctx, "DELETE FROM web_passkey_challenges; DELETE FROM account_passkeys"); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `UPDATE organization_management_tokens
			SET revoked_at=unixepoch() WHERE revoked_at IS NULL`)
		if err != nil || version < helpdeskSchemaVersion {
			return err
		}
		// A snapshot taken before a transfer cannot give the former technician a fresh lease.
		_, err = tx.ExecContext(ctx, `UPDATE assist_sessions SET handoff=NULL WHERE invite IN
			(SELECT id FROM assist_invites WHERE helpdesk_ticket<>'' AND closed_at IS NULL);
			UPDATE helpdesk_attempts SET state='revoked',ended_at=MIN(unixepoch(),(
				SELECT expires_at FROM assist_invites WHERE id=helpdesk_attempts.invite))
				WHERE ended_at IS NULL;
			UPDATE assist_invites SET state='revoked',reason='participant_revoked',closed_at=unixepoch()
				WHERE helpdesk_ticket<>'' AND closed_at IS NULL;`)
		if err != nil || version < organizationWebhookSchemaVersion {
			return err
		}
		if version >= supportBookingSchemaVersion {
			if _, err := tx.ExecContext(ctx, `UPDATE support_bookings AS b SET state='released',
				ended_at=MIN(b.ends_at,a.ended_at),revision=revision+1
				FROM helpdesk_attempts a WHERE b.id=a.booking AND b.state='claimed'
				AND a.state='revoked' AND a.ended_at IS NOT NULL`); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE organization_webhooks SET revoked_at=unixepoch(),signing_key=NULL
            WHERE revoked_at IS NULL`)
		if err != nil || version < organizationAccessSchemaVersion {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE organization_access_requests SET state='revoked'
			WHERE state IN ('pending','approved');
			UPDATE organization_delegations SET revoked_at=unixepoch() WHERE revoked_at IS NULL;
			UPDATE organization_grants SET revoked_at=unixepoch()
				WHERE revoked_at IS NULL AND (access_request_id IS NOT NULL OR EXISTS(
					SELECT 1 FROM settings WHERE key='organization.data-rules:' || organization_grants.organization_id));
			DELETE FROM settings WHERE key GLOB 'organization.desktop-proof:*' OR key GLOB 'organization.idle-lock:*';`)
		return err
	})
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
