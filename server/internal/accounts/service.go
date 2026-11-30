package accounts

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/mail"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/events"
	qdmail "quietdesk/server/internal/mail"
	"quietdesk/server/internal/ratelimit"
	"quietdesk/server/internal/secret"
	"quietdesk/server/internal/store"
)

type Service struct {
	DB                   *sql.DB
	Clock                clock.Clock
	Cipher               *secret.Cipher
	Passwords            *auth.Passwords
	Proofs               *auth.Proofs
	Limits               *ratelimit.Limiter
	Mail                 qdmail.Sender
	Events               events.Publisher
	Audit                audit.Log
	Logger               *slog.Logger
	BeforeDelete         func(context.Context, *sql.Tx, string) ([]string, error)
	RevokeGrantsOnDelete func(context.Context, []string)

	recoveryOnce  sync.Once
	recoverySlots chan struct{}
}

type Account struct {
	wire.AccountSummary
	Email         string
	EmailVerified bool
	Status        string

	passwordHash  string
	generation    int64
	totp          bool
	totpSecret    []byte
	totpLastStep  sql.NullInt64
	recoveryCodes string
}

const accountColumns = `id, username, display_name, role, COALESCE(email,''), email_verified,
	status, password_hash, auth_generation, totp_enabled, totp_secret, totp_last_step, recovery_codes`

func scanAccount(row *sql.Row) (Account, error) {
	var account Account
	err := row.Scan(&account.ID, &account.Username, &account.DisplayName, &account.Role, &account.Email,
		&account.EmailVerified, &account.Status, &account.passwordHash, &account.generation,
		&account.totp, &account.totpSecret, &account.totpLastStep, &account.recoveryCodes)
	return account, err
}

func (s *Service) Get(ctx context.Context, id string) (Account, error) {
	return getAccount(ctx, s.DB, id)
}

func getAccount(ctx context.Context, db store.DBTX, id string) (Account, error) {
	return scanAccount(db.QueryRowContext(ctx, `SELECT `+accountColumns+` FROM accounts WHERE id=?`, id))
}

func (s *Service) findLogin(ctx context.Context, name string) (Account, error) {
	return scanAccount(s.DB.QueryRowContext(ctx, `SELECT `+accountColumns+
		` FROM accounts WHERE username=? OR email=? ORDER BY username=? DESC LIMIT 1`, name, name, name))
}

var usernamePattern = regexp.MustCompile(`^[a-z0-9_.-]{3,32}$`)

func normalizeUsername(username string) string { return strings.ToLower(strings.TrimSpace(username)) }

func normalizeEmail(input string) (string, error) {
	input = strings.ToLower(strings.TrimSpace(input))
	if input == "" {
		return "", nil
	}
	address, err := mail.ParseAddress(input)
	if err != nil || address.Address != input || len(input) > 254 {
		return "", auth.Reject(wire.CodeBadRequest, "邮箱地址无效")
	}
	return input, nil
}

var weakPasswords = map[string]struct{}{
	"12345678": {}, "123456789": {}, "1234567890": {}, "11111111": {}, "00000000": {},
	"87654321": {}, "88888888": {}, "123123123": {}, "123456789a": {}, "abc12345": {},
	"password": {}, "password1": {}, "password123": {}, "password1234": {},
	"qwertyui": {}, "qwertyuiop": {}, "qwerty123": {}, "qwerty1234": {},
	"iloveyou": {}, "letmein123": {}, "administrator": {}, "admin1234": {},
	"welcome1": {}, "welcome123": {}, "changeme": {}, "quietdesk": {}, "quietdesk123": {},
}

func validatePassword(password, username, email string) error {
	length := utf8.RuneCountInString(password)
	_, weak := weakPasswords[strings.ToLower(password)]
	if !utf8.ValidString(password) || length < 8 || length > 128 || weak ||
		strings.EqualFold(password, username) || strings.EqualFold(password, email) {
		return auth.Reject(wire.CodeBadRequest, "密码须为 8 至 128 个字符，且不能使用账号标识或常见弱密码")
	}
	return nil
}

type NewAccount struct {
	Username    string
	Email       string
	DisplayName string
	Password    string
}

type Registration struct {
	NewAccount
	Invite string
	POW    *wire.POWSolution
	IP     string
}

func prepare(input NewAccount) (NewAccount, error) {
	input.Username = normalizeUsername(input.Username)
	if !usernamePattern.MatchString(input.Username) {
		return input, auth.Reject(wire.CodeBadRequest, "用户名须为 3 至 32 位字母、数字或 _ . -")
	}
	email, err := normalizeEmail(input.Email)
	if err != nil {
		return input, err
	}
	input.Email = email
	input.DisplayName = strings.TrimSpace(input.DisplayName)
	if input.DisplayName == "" {
		input.DisplayName = input.Username
	}
	if !wire.ValidDeviceName(input.DisplayName) {
		return input, auth.Reject(wire.CodeBadRequest, "显示名称无效")
	}
	return input, validatePassword(input.Password, input.Username, input.Email)
}

func (s *Service) Register(ctx context.Context, input Registration) (wire.AccountSummary, error) {
	settings, err := config.Read(ctx, s.DB)
	if err != nil {
		return wire.AccountSummary{}, err
	}
	if settings.Registration == wire.RegistrationClosed {
		return wire.AccountSummary{}, auth.Reject(wire.CodeNotAllowed, "管理员创建账号")
	}
	if delay := s.Limits.Allow(ratelimit.Key{Scope: "register-ip", Value: input.IP}, settings.Limits.RegisterIP); delay > 0 {
		return wire.AccountSummary{}, auth.Limited(delay)
	}
	if !s.Mail.Available() {
		_ = s.Mail.Send(ctx, "", qdmail.Verify, "")
		return wire.AccountSummary{}, auth.Reject(wire.CodeUnavailable, "邮件服务未配置")
	}
	account, err := prepare(input.NewAccount)
	if err != nil {
		return wire.AccountSummary{}, err
	}
	if account.Email == "" {
		return wire.AccountSummary{}, auth.Reject(wire.CodeBadRequest, "请输入邮箱地址")
	}
	if input.POW == nil || !s.Proofs.Consume(wire.POWRegister, *input.POW) {
		return wire.AccountSummary{}, s.Proofs.Required(wire.POWRegister, settings.POWDifficulty(wire.POWRegister))
	}
	username := ratelimit.Key{Scope: "register-username", Value: account.Username}
	email := ratelimit.Key{Scope: "register-email", Value: account.Email}
	if delay := s.Limits.AllowPair(username, email, settings.Limits.RegisterIP); delay > 0 {
		return wire.AccountSummary{}, auth.Limited(delay)
	}
	summary, err := s.create(ctx, account, "user", "pending", settings.Registration, input.Invite, input.IP, "")
	if err != nil {
		return wire.AccountSummary{}, err
	}
	return summary, s.RequestEmailCode(ctx, account.Email, qdmail.Verify, nil, input.IP)
}

func (s *Service) CreateAdmin(ctx context.Context, input NewAccount) (wire.AccountSummary, error) {
	return s.CreateAccount(ctx, input, "superadmin", "")
}

func (s *Service) CreateAccount(ctx context.Context, input NewAccount, role, ip string) (wire.AccountSummary, error) {
	switch role {
	case "user", "admin", "superadmin":
	default:
		return wire.AccountSummary{}, auth.Reject(wire.CodeBadRequest, "账号角色无效")
	}
	account, err := prepare(input)
	if err != nil {
		return wire.AccountSummary{}, err
	}
	return s.create(ctx, account, role, "active", "", "", ip, "")
}

func (s *Service) CreateFirstAdmin(ctx context.Context, input NewAccount, origin, ip string) (wire.AccountSummary, error) {
	if origin == "" {
		return wire.AccountSummary{}, auth.Reject(wire.CodeBadRequest, "请输入对外地址")
	}
	account, err := prepare(input)
	if err != nil {
		return wire.AccountSummary{}, err
	}
	return s.create(ctx, account, "superadmin", "active", "", "", ip, origin)
}

func (a Account) TOTPEnabled() bool { return a.totp }

func (s *Service) create(ctx context.Context, input NewAccount, role, status, registration, invite, ip, initialOrigin string) (wire.AccountSummary, error) {
	id, err := auth.NewUUID()
	if err != nil {
		return wire.AccountSummary{}, err
	}
	hash, err := s.Passwords.Hash(ctx, input.Password)
	if err != nil {
		return wire.AccountSummary{}, err
	}
	summary := wire.AccountSummary{ID: id, Username: input.Username, DisplayName: input.DisplayName, Role: role}
	now := s.Clock.Now().Unix()
	err = store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if initialOrigin != "" {
			var initialized bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM accounts WHERE role='superadmin')`).Scan(&initialized); err != nil {
				return err
			}
			if initialized {
				return auth.Reject(wire.CodeNotFound, "初始化已完成")
			}
			if err := config.UpdateTx(ctx, tx, func(settings *config.Settings) error {
				settings.PublicURL = initialOrigin
				return nil
			}); err != nil {
				return err
			}
		}
		if registration != "" {
			settings, err := config.Read(ctx, tx)
			if err != nil {
				return err
			}
			if settings.Registration != registration {
				return auth.Reject(wire.CodeNotAllowed, "注册方式已更新，请重试")
			}
			domain := strings.TrimSuffix(input.Email[strings.LastIndexByte(input.Email, '@')+1:], ".")
			var blocked bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM email_domain_blocks WHERE domain=?)",
				domain).Scan(&blocked); err != nil {
				return err
			}
			if blocked {
				return auth.Reject(wire.CodeBadRequest, "请更换邮箱地址")
			}
			if registration == wire.RegistrationInvite {
				if err := s.useInvite(ctx, tx, invite); err != nil {
					return err
				}
			}
		}
		var exists bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM accounts
			WHERE username=? OR (?<>'' AND email=?))`, input.Username, input.Email, input.Email).Scan(&exists)
		if err != nil {
			return err
		}
		if exists {
			return auth.Reject(wire.CodeBadRequest, "用户名或邮箱不可用")
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO accounts(
			id,username,email,display_name,password_hash,role,status,email_required,created_at,updated_at)
			VALUES(?,?,NULLIF(?,''),?,?,?,?,?,?,?)`, id, input.Username, input.Email, input.DisplayName, hash, role, status, registration != "", now, now)
		if err != nil {
			return err
		}
		kind, action := "account", "account.register"
		if registration == "" {
			kind, action = "admin", "admin.account.create"
		}
		actor := ""
		if initialOrigin != "" {
			actor = id
		}
		return s.Audit.Write(ctx, tx, audit.Entry{ActorKind: kind, ActorID: actor, Action: action, Target: id, IP: ip})
	})
	if err != nil {
		return wire.AccountSummary{}, err
	}
	return summary, nil
}

func (s *Service) CreateInvite(ctx context.Context, creator string, uses int, expires time.Time, note string) (string, error) {
	if uses < 1 || !expires.After(s.Clock.Now()) || len(note) > 1024 {
		return "", auth.Reject(wire.CodeBadRequest, "邀请码设置无效")
	}
	code, err := auth.RandomToken()
	if err != nil {
		return "", err
	}
	digest, err := auth.TokenDigest(code)
	if err != nil {
		return "", err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO invites(code,created_by,max_uses,expires_at,note)
		VALUES(?,NULLIF(?,''),?,?,?)`, hex.EncodeToString(digest), creator, uses, expires.Unix(), note)
	if err != nil {
		return "", err
	}
	return code, nil
}

func (s *Service) useInvite(ctx context.Context, db store.DBTX, code string) error {
	digest, err := auth.TokenDigest(code)
	if err != nil {
		return auth.Reject(wire.CodeTokenInvalid, "邀请码无效或已失效")
	}
	now := s.Clock.Now().Unix()
	result, err := db.ExecContext(ctx, `UPDATE invites SET used=used+1,exhausted_at=CASE WHEN used+1=max_uses THEN ? ELSE exhausted_at END
		WHERE code=? AND used<max_uses AND expires_at>?`, now, hex.EncodeToString(digest), now)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return auth.Reject(wire.CodeTokenInvalid, "邀请码无效或已失效")
	}
	return err
}

func (s *Service) SetDisabled(ctx context.Context, id string, disabled bool, ip string) error {
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if !disabled {
			var banned bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM account_bans WHERE account_id=?)", id).Scan(&banned); err != nil {
				return err
			}
			if banned {
				return auth.Reject(wire.CodeAccountDisabled, "请先在滥用管理中解除封禁")
			}
		} else if _, err := tx.ExecContext(ctx, "UPDATE account_bans SET was_disabled=1 WHERE account_id=?", id); err != nil {
			return err
		}
		status := "disabled"
		if !disabled {
			status = "active"
		}
		var resultingStatus string
		err := tx.QueryRowContext(ctx, `UPDATE accounts SET status=CASE WHEN ?='active'
			AND email_required=1 AND email_verified=0
			THEN 'pending' ELSE ? END, updated_at=? WHERE id=? RETURNING status`,
			status, status, s.Clock.Now().Unix(), id).Scan(&resultingStatus)
		if errors.Is(err, sql.ErrNoRows) {
			return auth.Reject(wire.CodeNotFound, "账号不存在")
		}
		if err != nil {
			return err
		}
		return s.Audit.Write(ctx, tx, audit.Entry{ActorKind: "admin", Action: "account.status", Target: id, IP: ip,
			Detail: map[string]any{"status": resultingStatus}})
	})
}

func (s *Service) Delete(ctx context.Context, id, ip string) error {
	var dirty []string
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		account, err := getAccount(ctx, tx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return auth.Reject(wire.CodeNotFound, "账号不存在")
		}
		if err != nil {
			return err
		}
		if s.BeforeDelete != nil {
			dirty, err = s.BeforeDelete(ctx, tx, id)
			if err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM email_codes WHERE email=?`, account.Email); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE session_attempts SET viewer_account='' WHERE viewer_account=?", id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM accounts WHERE id=?`, id); err != nil {
			return err
		}
		return s.Audit.Write(ctx, tx, audit.Entry{ActorKind: "admin", Action: "account.delete", Target: id, IP: ip})
	})
	if err == nil && s.RevokeGrantsOnDelete != nil {
		s.RevokeGrantsOnDelete(ctx, dirty)
	}
	return err
}

func (s *Service) Active(ctx context.Context, db store.DBTX, accountID string) (wire.AccountSummary, error) {
	account, err := getAccount(ctx, db, accountID)
	if err != nil {
		return wire.AccountSummary{}, err
	}
	if err := loginStatus(account); err != nil {
		return wire.AccountSummary{}, err
	}
	return account.AccountSummary, nil
}
