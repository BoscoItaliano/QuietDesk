package accounts

import (
	"context"
	"database/sql"
	"errors"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/ratelimit"
	"quietdesk/server/internal/store"
)

type LoginAttempt struct {
	Username string
	Password string
	TOTP     string
	POW      *wire.POWSolution
	IP       string
}

type LoginGrant struct {
	enterpriseOrg      string
	enterpriseProtocol string
	enterpriseMFA      bool
	account            Account
	totp               string
	ip                 string
	key                ratelimit.Key
	limit              config.Bucket
}

func (g LoginGrant) Account() wire.AccountSummary { return g.account.AccountSummary }

func badCredentials() error {
	return auth.Reject(wire.CodeInvalidCredentials, "用户名或密码错误")
}

func (s *Service) BeginLogin(ctx context.Context, attempt LoginAttempt) (LoginGrant, error) {
	return s.beginLogin(ctx, attempt, nil)
}

// BeginDeviceLogin verifies the bootstrap envelope after the shared login ingress limit.
func (s *Service) BeginDeviceLogin(ctx context.Context, attempt LoginAttempt, verify func() error) (LoginGrant, error) {
	return s.beginLogin(ctx, attempt, verify)
}

func (s *Service) beginLogin(ctx context.Context, attempt LoginAttempt, verify func() error) (LoginGrant, error) {
	settings, err := config.Read(ctx, s.DB)
	if err != nil {
		return LoginGrant{}, err
	}
	if delay := s.Limits.Allow(ratelimit.Key{Scope: "login-ip", Value: attempt.IP}, settings.Limits.LoginIP); delay > 0 {
		return LoginGrant{}, auth.Limited(delay)
	}
	if verify != nil {
		if err := verify(); err != nil {
			return LoginGrant{}, err
		}
	}
	name := normalizeUsername(attempt.Username)
	if len(name) > 254 {
		return LoginGrant{}, badCredentials()
	}
	account, err := s.findLogin(ctx, name)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return LoginGrant{}, err
	}
	// Known usernames and their verified aliases share the same backoff bucket.
	keyName := name
	if account.Username != "" && (name == account.Username || account.EmailVerified) {
		keyName = account.Username
	}
	key := ratelimit.Key{Scope: "login-account", Value: keyName}
	if err := s.checkLoginBackoff(key, attempt.POW, settings); err != nil {
		return LoginGrant{}, err
	}
	grant := LoginGrant{account: account, totp: attempt.TOTP, ip: attempt.IP, key: key, limit: settings.Limits.LoginFailures}
	known := account.ID != "" && (name == account.Username || account.EmailVerified)
	valid := false
	if known {
		valid, err = s.Passwords.Verify(ctx, account.passwordHash, attempt.Password)
	} else {
		err = s.Passwords.Simulate(ctx, attempt.Password)
	}
	if err != nil {
		return LoginGrant{}, err
	}
	if !valid {
		return LoginGrant{}, s.LoginFailed(ctx, grant, badCredentials())
	}
	if err := loginStatus(account); err != nil {
		return LoginGrant{}, s.LoginFailed(ctx, grant, err)
	}
	return grant, nil
}

func loginStatus(account Account) error {
	switch account.Status {
	case "active":
		return nil
	case "pending":
		return auth.Reject(wire.CodeEmailUnverified, "请先验证邮箱")
	default:
		return auth.Reject(wire.CodeAccountDisabled, "账号已停用")
	}
}

func (s *Service) checkLoginBackoff(key ratelimit.Key, proof *wire.POWSolution, settings config.Settings) error {
	failed, delay := s.Limits.FailureState(key)
	if delay > 0 {
		return auth.Limited(delay)
	}
	if failed && (proof == nil || !s.Proofs.Consume(wire.POWLogin, *proof)) {
		return s.Proofs.Required(wire.POWLogin, settings.POWDifficulty(wire.POWLogin))
	}
	return nil
}

func (s *Service) LimitOIDCStart(ctx context.Context, ip string) error {
	settings, err := config.Read(ctx, s.DB)
	if err != nil {
		return err
	}
	if delay := s.Limits.Allow(ratelimit.Key{Scope: "oidc-start-ip", Value: ip}, settings.Limits.LoginIP); delay > 0 {
		return auth.Limited(delay)
	}
	return nil
}

// BeginEnterpriseLogin applies the local login limits after a verified identity is resolved.
func (s *Service) BeginEnterpriseLogin(ctx context.Context, id, org, protocol string, mfa bool, attempt LoginAttempt) (LoginGrant, error) {
	settings, err := config.Read(ctx, s.DB)
	if err != nil {
		return LoginGrant{}, err
	}
	if delay := s.Limits.Allow(ratelimit.Key{Scope: "login-ip", Value: attempt.IP}, settings.Limits.LoginIP); delay > 0 {
		return LoginGrant{}, auth.Limited(delay)
	}
	account, err := getAccount(ctx, s.DB, id)
	if err != nil {
		return LoginGrant{}, err
	}
	key := ratelimit.Key{Scope: "login-account", Value: account.Username}
	if err := s.checkLoginBackoff(key, attempt.POW, settings); err != nil {
		return LoginGrant{}, err
	}
	return LoginGrant{account: account, totp: attempt.TOTP, ip: attempt.IP, key: key, limit: settings.Limits.LoginFailures, enterpriseOrg: org, enterpriseProtocol: protocol, enterpriseMFA: mfa}, nil
}

// CompleteLogin consumes a second factor and records success in the caller's transaction.
func (s *Service) CompleteLogin(ctx context.Context, tx *sql.Tx, grant LoginGrant) (wire.AccountSummary, error) {
	account, err := getAccount(ctx, tx, grant.account.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return wire.AccountSummary{}, badCredentials()
	}
	if err != nil {
		return wire.AccountSummary{}, err
	}
	if account.generation != grant.account.generation {
		return wire.AccountSummary{}, badCredentials()
	}
	if err := loginStatus(account); err != nil {
		return wire.AccountSummary{}, err
	}
	if grant.enterpriseOrg != "" && !grant.enterpriseMFA && !account.totp {
		return wire.AccountSummary{}, auth.Reject(wire.CodeNotAllowed, "请先用本地密码登录并开启两步验证")
	}
	if account.totp && !grant.enterpriseMFA {
		if grant.totp == "" {
			return wire.AccountSummary{}, auth.Reject(wire.CodeTOTPRequired, "请输入动态验证码或恢复码")
		}
		if err := s.consumeFactor(ctx, tx, account, grant.totp); err != nil {
			return wire.AccountSummary{}, err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE accounts SET last_login_at=? WHERE id=?`, s.Clock.Now().Unix(), account.ID)
	if err != nil {
		return wire.AccountSummary{}, err
	}
	entry := audit.Entry{ActorKind: "account", ActorID: account.ID, Action: "auth.login",
		Target: account.ID, IP: grant.ip}
	if grant.enterpriseOrg != "" {
		entry.Action = "auth." + grant.enterpriseProtocol + ".login"
		entry.OrganizationID, entry.Outcome = grant.enterpriseOrg, "ok"
	}
	err = s.Audit.Write(ctx, tx, entry)
	if err != nil {
		return wire.AccountSummary{}, err
	}
	return account.AccountSummary, nil
}

func (s *Service) LoginFailed(ctx context.Context, grant LoginGrant, err error) error {
	var failure auth.Failure
	if !errors.As(err, &failure) {
		return err
	}
	switch code := failure.Response.Error.Code; code {
	case wire.CodeInvalidCredentials, wire.CodeTOTPInvalid:
		s.Limits.RecordFailure(grant.key, grant.limit)
	case wire.CodeAccountDisabled, wire.CodeEmailUnverified, wire.CodeTOTPRequired:
	default:
		return err
	}
	entry := audit.Entry{ActorKind: "account", ActorID: grant.account.ID,
		Action: "auth.failure", IP: grant.ip, Detail: map[string]any{"code": failure.Response.Error.Code}}
	if grant.enterpriseOrg != "" {
		entry.OrganizationID, entry.Outcome = grant.enterpriseOrg, "denied"
	}
	if auditErr := s.Audit.Write(ctx, s.DB, entry); auditErr != nil {
		return auditErr
	}
	return err
}

func (s *Service) LoginCommitted(grant LoginGrant) {
	s.Limits.ClearFailures(grant.key)
}

func (s *Service) Login(ctx context.Context, attempt LoginAttempt) (wire.AccountSummary, error) {
	grant, err := s.BeginLogin(ctx, attempt)
	if err != nil {
		return wire.AccountSummary{}, err
	}
	var account wire.AccountSummary
	err = store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		var err error
		account, err = s.CompleteLogin(ctx, tx, grant)
		return err
	})
	if err != nil {
		return wire.AccountSummary{}, s.LoginFailed(ctx, grant, err)
	}
	s.LoginCommitted(grant)
	return account, nil
}
