package abuse

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/devices"
	"quietdesk/server/internal/events"
	"quietdesk/server/internal/secret"
	"quietdesk/server/internal/store"
)

type Service struct {
	DB      *sql.DB
	Clock   clock.Clock
	Cipher  *secret.Cipher
	Events  events.Publisher
	Devices *devices.Service
}

func badInput(message string) error { return auth.Reject(wire.CodeBadRequest, message) }
func notFound() error               { return auth.Reject(wire.CodeNotFound, "找不到对应记录") }

func authorize(ctx context.Context, db store.DBTX, actor auth.Actor, target string) error {
	var role string
	err := db.QueryRowContext(ctx, "SELECT role FROM accounts WHERE id=? AND status='active'", actor.AccountID).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) || err == nil && role != "admin" && role != "superadmin" {
		return auth.Reject(wire.CodeNotAllowed, "没有权限执行处置")
	}
	if err != nil || target == "" || role == "superadmin" {
		return err
	}
	var targetRole string
	err = db.QueryRowContext(ctx, "SELECT role FROM accounts WHERE id=?", target).Scan(&targetRole)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound()
	}
	if err != nil {
		return err
	}
	if targetRole != "user" {
		return auth.Reject(wire.CodeNotAllowed, "没有权限管理该账号")
	}
	return nil
}

func (s *Service) record(ctx context.Context, tx *sql.Tx, actor auth.Actor, action, target, account string) error {
	entry := audit.Entry{ActorKind: "admin", ActorID: actor.AccountID, Action: action, Target: target, IP: actor.IP, AccountID: account}
	if actor.AccountID == "" {
		entry.ActorKind = "service"
	}
	return (audit.Log{Clock: s.Clock}).Write(ctx, tx, entry)
}

func (s *Service) BanDevice(ctx context.Context, actor auth.Actor, uuid string) error {
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		return s.banDevice(ctx, tx, actor, uuid)
	})
}

func (s *Service) banDevice(ctx context.Context, tx *sql.Tx, actor auth.Actor, uuid string) error {
	var account, status string
	var key []byte
	err := tx.QueryRowContext(ctx, "SELECT account_id,status,sign_pub FROM devices WHERE uuid=?", uuid).Scan(&account, &status, &key)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound()
	}
	if err != nil {
		return err
	}
	if err := authorize(ctx, tx, actor, account); err != nil {
		return err
	}
	now := s.Clock.Now().Unix()
	if _, err := tx.ExecContext(ctx, `INSERT INTO device_bans(device_uuid,account_id,sign_pub,created_at) VALUES(?,?,?,?)
		ON CONFLICT(device_uuid) DO NOTHING`, uuid, account, key, now); err != nil {
		return err
	}
	if status == "active" {
		if err := s.Devices.RevokeInTransaction(ctx, tx, account, uuid, now); err != nil {
			return err
		}
	}
	return s.record(ctx, tx, actor, "abuse.device.ban", uuid, account)
}

func (s *Service) UnbanDevice(ctx context.Context, actor auth.Actor, uuid string) error {
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		var account string
		err := tx.QueryRowContext(ctx, "SELECT account_id FROM device_bans WHERE device_uuid=?", uuid).Scan(&account)
		if errors.Is(err, sql.ErrNoRows) {
			return notFound()
		}
		if err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM accounts WHERE id=?)", account).Scan(&exists); err != nil {
			return err
		}
		target := account
		if !exists {
			target = ""
		}
		if err := authorize(ctx, tx, actor, target); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM device_bans WHERE device_uuid=?", uuid); err != nil {
			return err
		}
		return s.record(ctx, tx, actor, "abuse.device.unban", uuid, account)
	})
}

func (s *Service) BanAccount(ctx context.Context, actor auth.Actor, account, reason string, expires *int64) error {
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		return s.banAccount(ctx, tx, actor, account, reason, expires)
	})
}

func (s *Service) banAccount(ctx context.Context, tx *sql.Tx, actor auth.Actor, account, reason string, expires *int64) error {
	now := s.Clock.Now().Unix()
	reason = strings.TrimSpace(reason)
	if !validText(reason, 500) || reason == "" || expires != nil && *expires <= now {
		return badInput("请输入封禁原因和有效的到期时间")
	}
	if err := authorize(ctx, tx, actor, account); err != nil {
		return err
	}
	var disabled bool
	err := tx.QueryRowContext(ctx, "SELECT status='disabled' FROM accounts WHERE id=?", account).Scan(&disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound()
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO account_bans(account_id,reason,expires_at,was_disabled,created_at) VALUES(?,?,?,?,?)
		ON CONFLICT(account_id) DO UPDATE SET reason=excluded.reason, expires_at=excluded.expires_at`,
		account, reason, expires, disabled, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE accounts SET status='disabled',auth_generation=auth_generation+1,updated_at=? WHERE id=?",
		now, account); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE devices SET status='revoked',revoked_at=? WHERE account_id=? AND status='active'",
		now, account); err != nil {
		return err
	}
	for _, statement := range []string{
		"DELETE FROM web_sessions WHERE account_id=?",
		"DELETE FROM web_links WHERE account_id=?",
		"DELETE FROM enroll_tokens WHERE account_id=?",
		"DELETE FROM device_codes WHERE account_id=?",
		"DELETE FROM email_codes WHERE email=(SELECT email FROM accounts WHERE id=?)",
	} {
		if _, err := tx.ExecContext(ctx, statement, account); err != nil {
			return err
		}
	}
	if err := s.Events.Publish(ctx, tx, events.Notification{AccountID: account, Type: wire.EventAccountSignedOut,
		Data: wire.AccountSignedOutEvent{Reason: "account_banned"}}); err != nil {
		return err
	}
	return s.record(ctx, tx, actor, "abuse.account.ban", account, account)
}

func validText(value string, maxRunes int) bool {
	return utf8.ValidString(value) && utf8.RuneCountInString(value) <= maxRunes &&
		!strings.ContainsFunc(value, func(c rune) bool { return unicode.IsControl(c) && c != '\n' && c != '\t' })
}

func (s *Service) UnbanAccount(ctx context.Context, actor auth.Actor, account string) error {
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := authorize(ctx, tx, actor, account); err != nil {
			return err
		}
		return s.restoreAccount(ctx, tx, actor, account, "abuse.account.unban")
	})
}

func (s *Service) restoreAccount(ctx context.Context, tx *sql.Tx, actor auth.Actor, account, action string) error {
	var wasDisabled bool
	err := tx.QueryRowContext(ctx, "DELETE FROM account_bans WHERE account_id=? RETURNING was_disabled", account).Scan(&wasDisabled)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound()
	}
	if err != nil {
		return err
	}
	if !wasDisabled {
		if _, err := tx.ExecContext(ctx, `UPDATE accounts SET status=CASE WHEN email_required=1 AND email_verified=0
			THEN 'pending' ELSE 'active' END, updated_at=? WHERE id=? AND status='disabled'`, s.Clock.Now().Unix(), account); err != nil {
			return err
		}
	}
	return s.record(ctx, tx, actor, action, account, account)
}

// ExpireAccountBans restores eligibility without reviving credentials revoked at the ban.
func (s *Service) ExpireAccountBans(ctx context.Context) error {
	var due bool
	if err := s.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM account_bans WHERE expires_at<=?)",
		s.Clock.Now().Unix()).Scan(&due); err != nil || !due {
		return err
	}
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT account_id FROM account_bans WHERE expires_at<=? ORDER BY expires_at LIMIT 32",
			s.Clock.Now().Unix())
		if err != nil {
			return err
		}
		defer rows.Close()
		var accounts []string
		for rows.Next() {
			var account string
			if err := rows.Scan(&account); err != nil {
				return err
			}
			accounts = append(accounts, account)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for _, account := range accounts {
			if err := s.restoreAccount(ctx, tx, auth.Actor{}, account, "abuse.account.expire"); err != nil {
				return err
			}
		}
		return nil
	})
}
