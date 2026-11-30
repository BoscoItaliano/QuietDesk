package accounts

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"strings"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

func totpDomain(id string) []byte { return []byte("QuietDesk TOTP " + id) }

func invalidFactor() error {
	return auth.Reject(wire.CodeTOTPInvalid, "动态验证码或恢复码无效")
}

func (s *Service) EnableTOTP(ctx context.Context, id, secretText, code string) ([]string, error) {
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
		result, err := tx.ExecContext(ctx, `UPDATE accounts SET totp_secret=?,totp_last_step=?,
			totp_enabled=1,recovery_codes=?,auth_generation=auth_generation+1,updated_at=?
			WHERE id=? AND status='active' AND totp_enabled=0`,
			sealed, step, string(hashesJSON), s.Clock.Now().Unix(), id)
		if err != nil {
			return err
		}
		if updated, err := result.RowsAffected(); err != nil {
			return err
		} else if updated != 1 {
			return auth.Reject(wire.CodeNotAllowed, "无法启用两步验证")
		}
		return s.Audit.Write(ctx, tx, audit.Entry{ActorKind: "account", ActorID: id, Action: "account.totp.enable", Target: id})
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
