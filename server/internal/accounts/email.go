package accounts

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"errors"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/events"
	"quietdesk/server/internal/mail"
	"quietdesk/server/internal/ratelimit"
	"quietdesk/server/internal/store"
)

const emailCodeTTL = 10 * time.Minute

func (s *Service) RequestEmailCode(ctx context.Context, rawEmail string, purpose mail.Purpose, proof *wire.POWSolution, ip string) error {
	email, err := normalizeEmail(rawEmail)
	if err != nil {
		return err
	}
	if email == "" || purpose != mail.Verify && purpose != mail.Reset {
		return auth.Reject(wire.CodeBadRequest, "邮箱验证码请求无效")
	}
	settings, err := config.Read(ctx, s.DB)
	if err != nil {
		return err
	}
	if purpose == mail.Reset {
		if delay := s.Limits.Allow(ratelimit.Key{Scope: "recovery-ip", Value: ip}, settings.Limits.LoginIP); delay > 0 {
			return auth.Limited(delay)
		}
		if proof == nil || !s.Proofs.Consume(wire.POWForgot, *proof) {
			return s.Proofs.Required(wire.POWForgot, settings.POWDifficulty(wire.POWForgot))
		}
	}
	if delay := s.Limits.Allow(ratelimit.Key{Scope: "email-address", Value: email}, settings.Limits.MailPerAddress); delay > 0 {
		return auth.Limited(delay)
	}
	if !s.Mail.Available() {
		_ = s.Mail.Send(ctx, "", purpose, "")
		return auth.Reject(wire.CodeUnavailable, "邮件服务未配置")
	}
	if purpose == mail.Reset {
		return s.queuePasswordRecovery(ctx, email)
	}
	return s.issueEmailCode(ctx, email, purpose)
}

func (s *Service) queuePasswordRecovery(ctx context.Context, email string) error {
	s.recoveryOnce.Do(func() { s.recoverySlots = make(chan struct{}, 16) })
	select {
	case s.recoverySlots <- struct{}{}:
		go func() {
			defer func() { <-s.recoverySlots }()
			job, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
			defer cancel()
			if err := s.issueEmailCode(job, email, mail.Reset); err != nil && s.Logger != nil {
				s.Logger.Warn("email delivery failed", "purpose", mail.Reset)
			}
		}()
		return nil
	default:
		return auth.Reject(wire.CodeUnavailable, "邮件服务暂不可用")
	}
}

func (s *Service) issueEmailCode(ctx context.Context, email string, purpose mail.Purpose) error {
	id, err := auth.NewUUID()
	if err != nil {
		return err
	}
	code, err := wire.GenerateSecret(wire.SecretDigits6)
	if err != nil {
		return err
	}
	now := s.Clock.Now()
	issued := false
	err = store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		var eligible bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM accounts WHERE email=? AND status<>'disabled'
			AND email_verified=?)`, email, purpose == mail.Reset).Scan(&eligible)
		if err != nil || !eligible {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM email_codes WHERE expires_at<=? OR (email=? AND purpose=?)`,
			now.Unix(), email, purpose); err != nil {
			return err
		}
		hash := sha256.Sum256([]byte(code))
		sealed := s.Cipher.Seal(hash[:], emailDomain(id, purpose))
		_, err = tx.ExecContext(ctx, `INSERT INTO email_codes(id,email,purpose,code_hash,expires_at) VALUES(?,?,?,?,?)`,
			id, email, purpose, sealed, now.Add(emailCodeTTL).Unix())
		issued = err == nil
		return err
	})
	if err != nil || !issued {
		return err
	}
	if err := s.Mail.Send(ctx, email, purpose, code); err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if _, err := s.DB.ExecContext(cleanup, `DELETE FROM email_codes WHERE id=?`, id); err != nil {
			return err
		}
		return auth.Reject(wire.CodeUnavailable, "暂时无法发送邮件")
	}
	return nil
}

func emailDomain(id string, purpose mail.Purpose) []byte {
	return []byte("QuietDesk email code " + string(purpose) + " " + id)
}

func (s *Service) consumeEmailCode(ctx context.Context, tx *sql.Tx, email string, purpose mail.Purpose, rawCode string) (bool, error) {
	var id string
	var stored []byte
	var attempts int
	err := tx.QueryRowContext(ctx, `SELECT id,code_hash,attempts FROM email_codes
		WHERE email=? AND purpose=? AND expires_at>? ORDER BY expires_at DESC LIMIT 1`,
		email, purpose, s.Clock.Now().Unix()).Scan(&id, &stored, &attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	hash, err := s.Cipher.Open(stored, emailDomain(id, purpose))
	if err != nil {
		return false, err
	}
	defer clear(hash)
	code, normalizationErr := wire.NormalizeSecret(wire.SecretDigits6, rawCode)
	expected := sha256.Sum256([]byte(code))
	match := normalizationErr == nil && subtle.ConstantTimeCompare(hash, expected[:]) == 1
	if match || attempts+1 >= 5 {
		_, err = tx.ExecContext(ctx, `DELETE FROM email_codes WHERE id=?`, id)
		return match, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE email_codes SET attempts=attempts+1 WHERE id=?`, id)
	return false, err
}

func invalidEmailCode() error {
	return auth.Reject(wire.CodeTokenInvalid, "邮箱验证码无效或已失效")
}

func (s *Service) VerifyEmail(ctx context.Context, rawEmail, code string) error {
	email, err := normalizeEmail(rawEmail)
	if err != nil {
		return err
	}
	valid := false
	err = store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		var err error
		valid, err = s.consumeEmailCode(ctx, tx, email, mail.Verify, code)
		if err != nil || !valid {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE accounts SET email_verified=1,
			status=CASE WHEN status='pending' THEN 'active' ELSE status END, updated_at=? WHERE email=?`,
			s.Clock.Now().Unix(), email)
		return err
	})
	if err != nil {
		return err
	}
	if !valid {
		return invalidEmailCode()
	}
	return nil
}

func (s *Service) ResetPassword(ctx context.Context, rawEmail, code, password, ip string) error {
	email, err := normalizeEmail(rawEmail)
	if err != nil {
		return err
	}
	valid := false
	err = store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		var err error
		valid, err = s.consumeEmailCode(ctx, tx, email, mail.Reset, code)
		if err != nil || !valid {
			return err
		}
		account, err := scanAccount(tx.QueryRowContext(ctx, `SELECT `+accountColumns+
			` FROM accounts WHERE email=? AND email_verified=1 AND status='active'`, email))
		if errors.Is(err, sql.ErrNoRows) {
			valid = false
			return nil
		}
		if err != nil {
			return err
		}
		if err := validatePassword(password, account.Username, account.Email); err != nil {
			return err
		}
		hash, err := s.Passwords.Hash(ctx, password)
		if err != nil {
			return err
		}
		return s.replacePassword(ctx, tx, account, hash, "account.password.reset", "", ip)
	})
	if err != nil {
		return err
	}
	if !valid {
		return invalidEmailCode()
	}
	return nil
}

func (s *Service) ChangePassword(ctx context.Context, id, current, password, ip string) error {
	account, err := s.Get(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return badCredentials()
	}
	if err != nil {
		return err
	}
	if err := loginStatus(account); err != nil {
		return err
	}
	good, err := s.Passwords.Verify(ctx, account.passwordHash, current)
	if err != nil {
		return err
	}
	if !good {
		return badCredentials()
	}
	return s.updatePassword(ctx, account, password, "account.password.change", account.ID, ip)
}

func (s *Service) ResetByAdmin(ctx context.Context, username, password string) error {
	account, err := scanAccount(s.DB.QueryRowContext(ctx, `SELECT `+accountColumns+
		` FROM accounts WHERE username=?`, normalizeUsername(username)))
	if errors.Is(err, sql.ErrNoRows) {
		return auth.Reject(wire.CodeNotFound, "账号不存在")
	}
	if err != nil {
		return err
	}
	return s.updatePassword(ctx, account, password, "admin.password.reset", "", "")
}

func (s *Service) updatePassword(ctx context.Context, account Account, password, action, actor, ip string) error {
	if err := validatePassword(password, account.Username, account.Email); err != nil {
		return err
	}
	hash, err := s.Passwords.Hash(ctx, password)
	if err != nil {
		return err
	}
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		return s.replacePassword(ctx, tx, account, hash, action, actor, ip)
	})
}

func (s *Service) replacePassword(ctx context.Context, tx *sql.Tx, account Account, hash, action, actor, ip string) error {
	now := s.Clock.Now().Unix()
	result, err := tx.ExecContext(ctx, `UPDATE accounts SET password_hash=?,updated_at=?,
		auth_generation=auth_generation+1 WHERE id=? AND auth_generation=? AND status=?`,
		hash, now, account.ID, account.generation, account.Status)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil {
		return err
	} else if count == 0 {
		return badCredentials()
	}
	if _, err := tx.ExecContext(ctx, `UPDATE devices SET status='revoked',revoked_at=? WHERE account_id=? AND status='active'`,
		now, account.ID); err != nil {
		return err
	}
	for _, statement := range []string{
		`DELETE FROM web_sessions WHERE account_id=?`, `DELETE FROM web_links WHERE account_id=?`,
		`DELETE FROM enroll_tokens WHERE account_id=?`, `DELETE FROM device_codes WHERE account_id=?`,
	} {
		if _, err := tx.ExecContext(ctx, statement, account.ID); err != nil {
			return err
		}
	}
	if err := s.Events.Publish(ctx, tx, events.Notification{AccountID: account.ID,
		Type: wire.EventAccountSignedOut, Data: wire.AccountSignedOutEvent{Reason: "password_changed"}}); err != nil {
		return err
	}
	kind := "account"
	if action == "admin.password.reset" {
		kind = "admin"
	}
	return s.Audit.Write(ctx, tx, audit.Entry{ActorKind: kind, ActorID: actor, Action: action, Target: account.ID, IP: ip})
}
