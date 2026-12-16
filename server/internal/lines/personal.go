package lines

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"unicode"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/events"
	"quietdesk/server/internal/outbound"
	"quietdesk/server/internal/store"
)

const (
	PersonalHeadscale = "headscale"
	PersonalTailscale = "tailscale"

	managed     = "managed"
	sharedKey   = "shared_key"
	interactive = "interactive"

	personalPriority = 10
)

type PersonalLine struct {
	ID, Kind, Name, ControlURL, Enrollment, Reason string
	Priority                                       int
	Enabled, Configured, Available                 bool
	CredentialExpiresAt                            *int64
}

type PersonalListing struct {
	CanCreate bool
	Lines     []PersonalLine
}

type PersonalInput struct {
	ID, Kind, Name, ControlURL, Enrollment string
	SharedKey, APIKey, User                string
	ClientID, ClientSecret                 string
	Tags                                   []string
	CredentialExpiresAt                    *int64
	ManagedConsent                         bool
}

type personalSecret struct {
	SharedKey    string   `json:"sharedKey,omitempty"`
	APIKey       string   `json:"apiKey,omitempty"`
	User         string   `json:"user,omitempty"`
	ClientID     string   `json:"clientID,omitempty"`
	ClientSecret string   `json:"clientSecret,omitempty"`
	Tags         []string `json:"tags,omitempty"`
}

type storedPersonal struct {
	PersonalLine
	sealed   []byte
	revision int64
}

type personalAccess struct {
	allowed  bool
	settings config.Settings
}

const personalPermissionColumn = "COALESCE(json_extract(perms_json,'$.personalLines'),1)"

func readPersonalPermission(ctx context.Context, db store.DBTX, account string) (bool, error) {
	var allowed bool
	var status string
	err := db.QueryRowContext(ctx, "SELECT status,"+personalPermissionColumn+" FROM accounts WHERE id=?", account).Scan(&status, &allowed)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return false, personalNotFound()
	case err != nil:
		return false, err
	case status == "disabled":
		return false, auth.Reject(wire.CodeAccountDisabled, "账号已停用")
	case status != "active":
		return false, auth.Reject(wire.CodeEmailUnverified, "请先验证邮箱")
	}
	return allowed, nil
}

func readPersonalAccess(ctx context.Context, db store.DBTX, account string) (personalAccess, error) {
	allowed, err := readPersonalPermission(ctx, db, account)
	if err != nil {
		return personalAccess{}, err
	}
	settings, err := config.Read(ctx, db)
	return personalAccess{allowed: allowed, settings: settings}, err
}

func (a personalAccess) canUse() bool { return a.allowed && a.settings.PersonalLines }

func (a personalAccess) allowlist() ([]netip.Prefix, error) {
	return outbound.ParseAllowlist(a.settings.PersonalLineAllowlist)
}

const personalFields = "id,kind,name,control_url,enrollment,secret_expires_at,priority,enabled"

func personalFieldsFor(item *PersonalLine) []any {
	return []any{&item.ID, &item.Kind, &item.Name, &item.ControlURL, &item.Enrollment,
		&item.CredentialExpiresAt, &item.Priority, &item.Enabled}
}

func scanPersonal(row scanner) (storedPersonal, error) {
	var item storedPersonal
	err := row.Scan(append(personalFieldsFor(&item.PersonalLine), &item.sealed, &item.revision)...)
	item.Configured = item.sealed != nil
	return item, err
}

func personalNotFound() error { return auth.Reject(wire.CodeNotFound, "找不到该线路") }

func findPersonal(ctx context.Context, db store.DBTX, account, id string) (storedPersonal, error) {
	if wire.IsPlatformLineID(id) || !wire.ValidLineID(id) {
		return storedPersonal{}, personalNotFound()
	}
	item, err := scanPersonal(db.QueryRowContext(ctx, "SELECT "+personalFields+",secret,revision FROM account_lines WHERE account_id=? AND id=?", account, id))
	if errors.Is(err, sql.ErrNoRows) {
		return storedPersonal{}, personalNotFound()
	}
	return item, err
}

func personalID() (string, error) {
	var random [7]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	encoding := base32.StdEncoding.WithPadding(base32.NoPadding)
	return "ln_" + strings.ToLower(encoding.EncodeToString(random[:])), nil
}

func (l *PersonalLine) setAvailability(allowed bool, now int64) {
	switch {
	case !allowed || !l.Enabled:
		l.Reason = "disabled"
	case l.CredentialExpiresAt != nil && *l.CredentialExpiresAt <= now:
		l.Reason = "credential_expired"
	default:
		l.Available = true
	}
}

func (s *Service) ListPersonal(ctx context.Context, accountID string) (PersonalListing, error) {
	access, err := readPersonalAccess(ctx, s.db, accountID)
	if err != nil {
		return PersonalListing{}, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+personalFields+",secret IS NOT NULL FROM account_lines WHERE account_id=? ORDER BY priority,kind", accountID)
	if err != nil {
		return PersonalListing{}, err
	}
	defer rows.Close()
	result := PersonalListing{CanCreate: access.canUse(), Lines: []PersonalLine{}}
	now := s.clock.Now().Unix()
	for rows.Next() {
		var item PersonalLine
		if err := rows.Scan(append(personalFieldsFor(&item), &item.Configured)...); err != nil {
			return PersonalListing{}, err
		}
		item.setAvailability(result.CanCreate, now)
		result.Lines = append(result.Lines, item)
	}
	return result, rows.Err()
}

func (s *Service) PersonalKind(ctx context.Context, actor auth.Actor, id string) (string, error) {
	if err := auth.RequireActive(ctx, s.db, actor); err != nil {
		return "", err
	}
	if wire.IsPlatformLineID(id) || !wire.ValidLineID(id) {
		return "", personalNotFound()
	}
	var kind string
	err := s.db.QueryRowContext(ctx, "SELECT kind FROM account_lines WHERE account_id=? AND id=?",
		actor.AccountID, id).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return "", personalNotFound()
	}
	return kind, err
}

func (s *Service) loadUsablePersonal(ctx context.Context, db store.DBTX, actor auth.Actor, id string) (storedPersonal, error) {
	if err := auth.RequireActive(ctx, db, actor); err != nil {
		return storedPersonal{}, err
	}
	item, err := findPersonal(ctx, db, actor.AccountID, id)
	if err != nil {
		return storedPersonal{}, err
	}
	access, err := readPersonalAccess(ctx, db, actor.AccountID)
	if err != nil {
		return storedPersonal{}, err
	}
	item.setAvailability(access.canUse(), s.clock.Now().Unix())
	if !item.Available {
		message := "个人线路不可用"
		if item.Reason == "credential_expired" {
			message = "共享接入密钥已过期"
		}
		return storedPersonal{}, auth.Reject(wire.CodeLineUnavailable, message)
	}
	return item, nil
}

func personalInputError(message string) error { return auth.Reject(wire.CodeBadRequest, message) }

func validPersonalText(value string, max int) bool {
	return value != "" && len(value) <= max && strings.IndexFunc(value, unicode.IsControl) < 0
}

func validProviderTag(tag string) bool {
	name, ok := strings.CutPrefix(tag, "tag:")
	if !ok || len(name) == 0 || len(name) > 63 || name[0] < 'a' || name[0] > 'z' {
		return false
	}
	for _, c := range name[1:] {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

func normalizePersonalInput(input PersonalInput) (PersonalInput, error) {
	input.Name = strings.TrimSpace(input.Name)
	if !wire.ValidDeviceName(input.Name) {
		return PersonalInput{}, personalInputError("请输入有效的线路名称")
	}
	switch input.Kind {
	case PersonalHeadscale:
		origin, err := outbound.NormalizeHTTPS(input.ControlURL)
		if err != nil {
			return PersonalInput{}, personalInputError("请输入有效的 Headscale HTTPS 控制地址")
		}
		input.ControlURL = origin
	case PersonalTailscale:
		if strings.TrimSpace(input.ControlURL) != "" {
			return PersonalInput{}, personalInputError("官方 Tailscale 线路使用固定控制地址")
		}
		input.ControlURL = ""
	default:
		return PersonalInput{}, personalInputError("请选择有效的线路类型")
	}
	switch input.Enrollment {
	case managed:
		if !input.ManagedConsent {
			return PersonalInput{}, personalInputError("请先确认托管凭据说明")
		}
		input.CredentialExpiresAt = nil
	case interactive:
		input.CredentialExpiresAt = nil
	case sharedKey:
	default:
		return PersonalInput{}, personalInputError("请选择有效的接入方式")
	}
	return input, nil
}

func personalAAD(account, id string) []byte { return []byte("personal-line:" + account + ":" + id) }

func (s *Service) personalCredentials(account string, item storedPersonal) (personalSecret, error) {
	if item.sealed == nil {
		return personalSecret{}, nil
	}
	plaintext, err := s.cipher.Open(item.sealed, personalAAD(account, item.ID))
	if err != nil {
		return personalSecret{}, err
	}
	defer clear(plaintext)
	var values personalSecret
	err = json.Unmarshal(plaintext, &values)
	return values, err
}

func (s *Service) preparePersonal(ctx context.Context, actor auth.Actor, input PersonalInput,
	prior storedPersonal, access personalAccess) (storedPersonal, error) {
	item := storedPersonal{PersonalLine: PersonalLine{
		ID: input.ID, Kind: input.Kind, Name: input.Name, ControlURL: input.ControlURL,
		Enrollment: input.Enrollment, Priority: personalPriority, Enabled: true,
		CredentialExpiresAt: input.CredentialExpiresAt,
	}}
	if prior.ID != "" {
		item.Enabled, item.Priority = prior.Enabled, prior.Priority
	} else {
		var err error
		item.ID, err = personalID()
		if err != nil {
			return storedPersonal{}, err
		}
	}
	if input.Enrollment == interactive {
		return item, nil
	}
	keep := prior.Configured && prior.Kind == input.Kind && prior.ControlURL == input.ControlURL &&
		prior.Enrollment == input.Enrollment
	values, err := s.resolvePersonalCredentials(actor.AccountID, input, prior, keep)
	if err != nil {
		return storedPersonal{}, err
	}
	if input.Enrollment == sharedKey {
		if item.CredentialExpiresAt == nil && keep && strings.TrimSpace(input.SharedKey) == "" {
			item.CredentialExpiresAt = prior.CredentialExpiresAt
		}
		if item.CredentialExpiresAt == nil || *item.CredentialExpiresAt <= s.clock.Now().Unix() {
			return storedPersonal{}, personalInputError("共享密钥需填写尚未到期的有效期")
		}
	}
	payload, err := json.Marshal(values)
	if err != nil {
		return storedPersonal{}, err
	}
	defer clear(payload)
	item.sealed = s.cipher.Seal(payload, personalAAD(actor.AccountID, item.ID))
	if input.Enrollment == managed {
		if err := s.validateManaged(ctx, actor, item.PersonalLine, values, access); err != nil {
			return storedPersonal{}, err
		}
	}
	return item, nil
}

func (s *Service) resolvePersonalCredentials(account string, input PersonalInput, prior storedPersonal, keep bool) (personalSecret, error) {
	switch {
	case input.Enrollment == sharedKey:
		key := strings.TrimSpace(input.SharedKey)
		if keep && key == "" {
			return s.personalCredentials(account, prior)
		}
		if !validPersonalText(key, 4096) {
			return personalSecret{}, personalInputError("请输入有效的共享预授权密钥")
		}
		return personalSecret{SharedKey: key}, nil
	case input.Kind == PersonalHeadscale:
		key, user := strings.TrimSpace(input.APIKey), strings.TrimSpace(input.User)
		if keep && key == "" && user == "" {
			return s.personalCredentials(account, prior)
		}
		if !validPersonalText(key, 4096) || !validPersonalText(user, 255) {
			return personalSecret{}, personalInputError("请输入 Headscale API Key 和用户名")
		}
		return personalSecret{APIKey: key, User: user}, nil
	default:
		client, key := strings.TrimSpace(input.ClientID), strings.TrimSpace(input.ClientSecret)
		if keep && client == "" && key == "" && len(input.Tags) == 0 {
			return s.personalCredentials(account, prior)
		}
		if !validPersonalText(client, 512) || !validPersonalText(key, 4096) || len(input.Tags) < 1 || len(input.Tags) > 16 {
			return personalSecret{}, personalInputError("请输入 Tailscale OAuth 客户端 ID、密钥和至少一个标签")
		}
		tags := make([]string, 0, len(input.Tags))
		for _, tag := range input.Tags {
			tag = strings.ToLower(strings.TrimSpace(tag))
			if !validProviderTag(tag) {
				return personalSecret{}, personalInputError("Tailscale 标签格式无效")
			}
			if !slices.Contains(tags, tag) {
				tags = append(tags, tag)
			}
		}
		return personalSecret{ClientID: client, ClientSecret: key, Tags: tags}, nil
	}
}

func (s *Service) PutPersonal(ctx context.Context, actor auth.Actor, input PersonalInput) error {
	access, err := readPersonalAccess(ctx, s.db, actor.AccountID)
	if err != nil {
		return err
	}
	if !access.canUse() {
		return auth.Reject(wire.CodeNotAllowed, "当前账号不能配置个人线路")
	}
	input, err = normalizePersonalInput(input)
	if err != nil {
		return err
	}
	var prior storedPersonal
	if input.ID != "" {
		prior, err = findPersonal(ctx, s.db, actor.AccountID, input.ID)
		if err != nil {
			return err
		}
		if prior.Kind != input.Kind {
			return personalInputError("既有线路的类型不能更改")
		}
	} else if err := requireFreeKind(ctx, s.db, actor.AccountID, input.Kind); err != nil {
		return err
	}
	item, err := s.preparePersonal(ctx, actor, input, prior, access)
	if err != nil {
		return err
	}
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		current, err := readPersonalAccess(ctx, tx, actor.AccountID)
		if err != nil {
			return err
		}
		if !current.canUse() || input.Enrollment == managed &&
			!slices.Equal(access.settings.PersonalLineAllowlist, current.settings.PersonalLineAllowlist) {
			return auth.Reject(wire.CodeNotAllowed, "个人线路策略已更新，请刷新后重试")
		}
		if item.CredentialExpiresAt != nil && *item.CredentialExpiresAt <= s.clock.Now().Unix() {
			return personalInputError("共享密钥已过期")
		}
		action := "personal.line.create"
		if prior.ID == "" {
			if err := requireFreeKind(ctx, tx, actor.AccountID, item.Kind); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO account_lines
				(id,account_id,kind,name,control_url,enrollment,secret,secret_expires_at,priority,enabled)
				VALUES(?,?,?,?,?,?,?,?,?,?)`, item.ID, actor.AccountID, item.Kind, item.Name,
				item.ControlURL, item.Enrollment, item.sealed, item.CredentialExpiresAt, item.Priority, item.Enabled)
		} else {
			action = "personal.line.update"
			row, readErr := findPersonal(ctx, tx, actor.AccountID, item.ID)
			if readErr != nil {
				return readErr
			}
			if row.revision != prior.revision {
				return personalInputError("线路已更新，请刷新后重试")
			}
			_, err = tx.ExecContext(ctx, `UPDATE account_lines SET name=?,control_url=?,enrollment=?,secret=?,
				secret_expires_at=?,revision=revision+1 WHERE id=? AND account_id=?`, item.Name,
				item.ControlURL, item.Enrollment, item.sealed, item.CredentialExpiresAt, item.ID, actor.AccountID)
			if err == nil && (row.ControlURL != item.ControlURL || row.Enrollment != item.Enrollment) {
				err = clearPersonalNodes(ctx, tx, actor.AccountID, item.ID)
			}
		}
		if err != nil {
			return err
		}
		return s.recordPersonalChange(ctx, tx, actor, item.PersonalLine, action)
	})
}

func requireFreeKind(ctx context.Context, db store.DBTX, account, kind string) error {
	var exists bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM account_lines WHERE account_id=? AND kind=?)`,
		account, kind).Scan(&exists)
	if err == nil && exists {
		return personalInputError("每类个人线路只能保存一条")
	}
	return err
}

func clearPersonalNodes(ctx context.Context, db store.DBTX, account, id string) error {
	_, err := db.ExecContext(ctx, "DELETE FROM device_nodes WHERE account_id=? AND line_id=?", account, id)
	return err
}

func (s *Service) SetPersonalEnabled(ctx context.Context, actor auth.Actor, id string, enabled bool) error {
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		item, err := findPersonal(ctx, tx, actor.AccountID, id)
		if err != nil {
			return err
		}
		access, err := readPersonalAccess(ctx, tx, actor.AccountID)
		if err != nil {
			return err
		}
		if enabled && !access.canUse() {
			return auth.Reject(wire.CodeNotAllowed, "当前账号不能启用个人线路")
		}
		if item.Enabled == enabled {
			return nil
		}
		_, err = tx.ExecContext(ctx, `UPDATE account_lines SET enabled=?,revision=revision+1
			WHERE id=? AND account_id=?`, enabled, id, actor.AccountID)
		if err != nil {
			return err
		}
		if !enabled {
			if err := clearPersonalNodes(ctx, tx, actor.AccountID, id); err != nil {
				return err
			}
		}
		item.Enabled = enabled
		return s.recordPersonalChange(ctx, tx, actor, item.PersonalLine, "personal.line.enabled")
	})
}

func (s *Service) DeletePersonal(ctx context.Context, actor auth.Actor, id string) error {
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if _, err := readPersonalAccess(ctx, tx, actor.AccountID); err != nil {
			return err
		}
		item, err := findPersonal(ctx, tx, actor.AccountID, id)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM account_lines WHERE id=? AND account_id=?", id, actor.AccountID); err != nil {
			return err
		}
		return s.recordPersonalChange(ctx, tx, actor, item.PersonalLine, "personal.line.delete")
	})
}

func (s *Service) recordPersonalChange(ctx context.Context, tx *sql.Tx, actor auth.Actor, item PersonalLine, action string) error {
	if err := s.auditPersonal(ctx, tx, actor, item, action, map[string]any{
		"kind": item.Kind, "enrollment": item.Enrollment, "enabled": item.Enabled,
	}); err != nil {
		return err
	}
	return s.accountLinesChanged(ctx, tx, []string{actor.AccountID})
}

func (s *Service) auditPersonal(ctx context.Context, db store.DBTX, actor auth.Actor, item PersonalLine, action string, detail map[string]any) error {
	kind, id := "account", actor.AccountID
	if actor.DeviceUUID != "" {
		kind, id = "device", actor.DeviceUUID
	}
	return (audit.Log{Clock: s.clock}).Write(ctx, db, audit.Entry{
		ActorKind: kind, ActorID: id, Action: action, Target: item.ID, IP: actor.IP, Detail: detail,
	})
}

func (s *Service) accountLinesChanged(ctx context.Context, tx *sql.Tx, accounts []string) error {
	if len(accounts) == 0 {
		return nil
	}
	revision, err := bumpRevision(ctx, tx)
	if err != nil || s.events == nil {
		return err
	}
	for _, account := range accounts {
		if err := s.publishLinesChanged(ctx, tx, account, revision); err != nil {
			return err
		}
		if err := s.events.Publish(ctx, tx, events.Notification{AccountID: account, Type: wire.EventDirectoryChanged}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) publishLinesChanged(ctx context.Context, tx *sql.Tx, account string, revision int64) error {
	if s.events == nil {
		return nil
	}
	return s.events.Publish(ctx, tx, events.Notification{
		AccountID: account, Type: wire.EventLinesChanged, Data: wire.RevisionEvent{Rev: revision},
	})
}
