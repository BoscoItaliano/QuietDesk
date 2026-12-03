package accounts

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/ratelimit"
	"quietdesk/server/internal/store"
)

func totpDomain(id string) []byte { return []byte("QuietDesk TOTP " + id) }

func invalidFactor() error {
	return auth.Reject(wire.CodeTOTPInvalid, "动态验证码或恢复码无效")
}

func (s *Service) EnableTOTP(ctx context.Context, id, secretText, code string) ([]string, error) {
	return s.enableTOTP(ctx, id, secretText, code, nil)
}

func (s *Service) EnableWebTOTP(ctx context.Context, id, secretText, code string, sessionDigest []byte) ([]string, error) {
	return s.enableTOTP(ctx, id, secretText, code, sessionDigest)
}

func (s *Service) enableTOTP(ctx context.Context, id, secretText, code string, sessionDigest []byte) ([]string, error) {
	secret, err := auth.DecodeTOTPSecret(secretText)
	if err != nil {
		return nil, invalidFactor()
	}
	defer clear(secret)
	step, valid := auth.MatchTOTP(secret, code, s.Clock.Now(), -1)
	if !valid {
		return nil, invalidFactor()
	}
	codes, err := auth.NewRecoveryCodes()
	if err != nil {
		return nil, err
	}
	hashes := make([]string, 0, len(codes))
	for _, code := range codes {
		digest := recoveryHash(id, code)
		hashes = append(hashes, hex.EncodeToString(digest[:]))
	}
	hashesJSON, err := json.Marshal(hashes)
	if err != nil {
		return nil, err
	}
	sealed := s.Cipher.Seal(secret, totpDomain(id))
	err = store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		now := s.Clock.Now().Unix()
		if len(sessionDigest) != 0 {
			var current bool
			err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM web_sessions
				WHERE account_id=? AND id_hash=? AND expires_at>?)`, id, sessionDigest, now).Scan(&current)
			if err != nil {
				return err
			}
			if !current {
				return auth.Reject(wire.CodeNotAllowed, "网页会话已退出，请重新登录")
			}
		}
		var role string
		err := tx.QueryRowContext(ctx, `UPDATE accounts SET totp_secret=?,totp_last_step=?,
			totp_enabled=1,recovery_codes=?,auth_generation=auth_generation+1,updated_at=?
			WHERE id=? AND status='active' AND totp_enabled=0 RETURNING role`,
			sealed, step, string(hashesJSON), now, id).Scan(&role)
		if errors.Is(err, sql.ErrNoRows) {
			return auth.Reject(wire.CodeNotAllowed, "无法启用两步验证")
		}
		if err != nil {
			return err
		}
		settings, err := config.Read(ctx, tx)
		if err != nil {
			return err
		}
		entry := audit.Entry{ActorKind: "account", ActorID: id, Action: "account.totp.enable", Target: id}
		if settings.RequireTOTP(role) {
			// Password-only sessions in other browsers must not inherit the stronger authentication.
			result, err := tx.ExecContext(ctx, `DELETE FROM web_sessions WHERE account_id=? AND (? OR id_hash<>?)`,
				id, len(sessionDigest) == 0, sessionDigest)
			if err != nil {
				return err
			}
			revoked, err := result.RowsAffected()
			if err != nil {
				return err
			}
			entry.Detail = map[string]any{"revokedWebSessions": revoked}
		}
		return s.Audit.Write(ctx, tx, entry)
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

func (s *Service) DisableTOTP(ctx context.Context, id, code string) error {
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		account, err := getAccount(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := loginStatus(account); err != nil {
			return err
		}
		settings, err := config.Read(ctx, tx)
		if err != nil {
			return err
		}
		if settings.RequireTOTP(account.Role) {
			return auth.Reject(wire.CodeNotAllowed, "服务要求此账号保持两步验证开启")
		}
		if !account.totp {
			return nil
		}
		if err := s.consumeFactor(ctx, tx, account, code); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE accounts SET totp_enabled=0, totp_secret=NULL,
			totp_last_step=NULL,recovery_codes='[]',auth_generation=auth_generation+1,updated_at=? WHERE id=?`,
			s.Clock.Now().Unix(), id)
		if err != nil {
			return err
		}
		return s.Audit.Write(ctx, tx, audit.Entry{ActorKind: "account", ActorID: id, Action: "account.totp.disable", Target: id})
	})
}

func recoveryHash(id, code string) [32]byte { return sha256.Sum256([]byte(id + "|" + code)) }

func (s *Service) consumeFactor(ctx context.Context, tx *sql.Tx, account Account, rawCode string) error {
	code := strings.ToUpper(strings.TrimSpace(rawCode))
	if len(code) == 6 {
		secret, err := s.Cipher.Open(account.totpSecret, totpDomain(account.ID))
		if err != nil {
			return err
		}
		defer clear(secret)
		previous := int64(-1)
		if account.totpLastStep.Valid {
			previous = account.totpLastStep.Int64
		}
		step, valid := auth.MatchTOTP(secret, code, s.Clock.Now(), previous)
		if !valid {
			return invalidFactor()
		}
		_, err = tx.ExecContext(ctx, `UPDATE accounts SET totp_last_step=? WHERE id=?`, step, account.ID)
		return err
	}
	if len(code) != 10 {
		return invalidFactor()
	}
	var hashes []string
	if err := json.Unmarshal([]byte(account.recoveryCodes), &hashes); err != nil {
		return err
	}
	expected := recoveryHash(account.ID, code)
	expectedText := hex.EncodeToString(expected[:])
	remaining := hashes[:0]
	for _, hash := range hashes {
		if subtle.ConstantTimeCompare([]byte(hash), []byte(expectedText)) == 0 {
			remaining = append(remaining, hash)
		}
	}
	if len(remaining) == len(hashes) {
		return invalidFactor()
	}
	encoded, err := json.Marshal(remaining)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE accounts SET recovery_codes=? WHERE id=?`, string(encoded), account.ID)
	return err
}

// VerifyWebTOTP consumes a live code in the same transaction as the sensitive
// action. Recovery credentials continue to work for ordinary sign-in.
func (s *Service) VerifyWebTOTP(ctx context.Context, tx *sql.Tx, id string, session []byte, code, ip string) error {
	settings, err := config.Read(ctx, tx)
	if err != nil {
		return err
	}
	for _, key := range []ratelimit.Key{{Scope: "step-up-ip", Value: ip}, {Scope: "step-up-account", Value: id}} {
		if delay := s.Limits.Allow(key, settings.Limits.LoginIP); delay > 0 {
			return auth.Limited(delay)
		}
	}
	var live bool
	now := s.Clock.Now()
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM web_sessions
		WHERE account_id=? AND id_hash=? AND expires_at>? AND last_seen_at>?)`,
		id, session, now.Unix(), now.Add(-12*time.Hour).Unix()).Scan(&live); err != nil {
		return err
	}
	if !live {
		return auth.Reject(wire.CodeNotAllowed, "网页会话已退出，请重新登录")
	}
	account, err := getAccount(ctx, tx, id)
	if err != nil {
		return err
	}
	if !account.totp {
		return auth.Reject(wire.CodeTOTPRequired, "请先在账号安全中启用动态验证码")
	}
	code = strings.TrimSpace(code)
	if len(code) != 6 {
		return invalidFactor()
	}
	return s.consumeFactor(ctx, tx, account, code)
}
