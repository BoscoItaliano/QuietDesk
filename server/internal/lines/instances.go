// Package lines owns account network configuration, enrollment and Headscale policy.
package lines

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/events"
	"quietdesk/server/internal/headscale"
	"quietdesk/server/internal/lineprovider"
	"quietdesk/server/internal/secret"
	"quietdesk/server/internal/store"
)

const (
	Platform      = "platform"
	Explicit      = "explicit"
	AutogroupSelf = "autogroup_self"
)

var (
	ErrPolicyConfirmation = errors.New("确认覆盖现有 Headscale 策略后才能接入")
	ErrPolicyMode         = errors.New("Headscale 需使用数据库策略模式")
	ErrUnsupportedVersion = errors.New("需要 Headscale v0.29.8 或更新版本")
	ErrInstanceInUse      = errors.New("实例仍有分配或待清理资源")
	ErrManagementOrigin   = errors.New("该控制地址或管理地址已登记")
	ErrManagementKey      = errors.New("无法解密 Headscale 管理密钥")
)

type Health struct {
	CheckedAt    int64    `json:"checkedAt"`
	Version      string   `json:"version"`
	Failures     int      `json:"failures"`
	Nodes        int      `json:"nodes"`
	PolicyFailed bool     `json:"policyFailed"`
	Orphans      []Orphan `json:"orphans,omitempty"`
}

type Orphan struct {
	ID       string `json:"id"`
	Hostname string `json:"hostname"`
	User     string `json:"user"`
}

type Instance struct {
	ID, Name, ControlURL, ManagementURL string
	APIKeyExpiresAt                     *int64
	MaxAccounts, MaxNodes               int
	Isolation                           string
	GrantsEnabled                       bool
	MaxActiveGrants                     int
	Enabled                             bool
	Drain                               bool
	AccountCount                        int
	ReservedAccounts                    int
	Health                              Health
}

type InstanceConfig struct {
	Instance
	APIKey string
}

type Service struct {
	db     *sql.DB
	cipher *secret.Cipher
	clock  clock.Clock
	events events.Publisher
	ctx    context.Context

	changes      sync.Mutex
	cleaning     sync.Mutex
	grantSync    sync.Mutex
	mu           sync.Mutex
	workers      map[string]*policyWorker
	policyWrites atomic.Uint64
	policyNanos  atomic.Uint64

	issuePersonalKey  personalIssuer
	revokePersonalKey personalRevoker
}

func New(ctx context.Context, db *sql.DB, cipher *secret.Cipher, clk clock.Clock, publisher events.Publisher) *Service {
	return &Service{
		ctx: ctx, db: db, cipher: cipher, clock: clk, events: publisher,
		workers: make(map[string]*policyWorker), issuePersonalKey: lineprovider.Issue, revokePersonalKey: lineprovider.Revoke,
	}
}

type storedInstance struct {
	Instance
	sealedKey         []byte
	policyHash        string
	policyPendingHash string
}

func (i storedInstance) ownsPolicy(hash string) bool {
	return hash == i.policyHash || hash == i.policyPendingHash
}

func (i Instance) origin() string {
	if i.ManagementURL != "" {
		return i.ManagementURL
	}
	return i.ControlURL
}

func (i Instance) healthy() bool {
	return i.Health.CheckedAt != 0 && i.Health.Failures < 3 && headscale.SupportedVersion(i.Health.Version)
}

func (i Instance) CapacityWarning() bool {
	return 5*i.OccupiedAccounts() >= 4*i.MaxAccounts || 5*i.Health.Nodes >= 4*i.MaxNodes
}

func (i Instance) OccupiedAccounts() int { return i.AccountCount + i.ReservedAccounts }

const instanceSelect = `SELECT h.id,h.name,h.control_url,h.management_url,h.api_key,h.api_key_expires_at,
	h.max_accounts,h.max_nodes,h.isolation,h.grants_enabled,h.max_active_grants,h.enabled,h.drain,h.health_json,h.policy_hash,h.policy_pending_hash,
	(SELECT count(*) FROM account_hs a WHERE a.instance_id=h.id),
	(SELECT count(*) FROM hs_migrations m WHERE (m.target_id=h.id AND m.active=0) OR (m.source_id=h.id AND m.active=1))
	FROM hs_instances h`

type scanner interface{ Scan(...any) error }

func scanInstance(r scanner) (storedInstance, error) {
	var result storedInstance
	var management, hash, pending sql.NullString
	var health string
	err := r.Scan(&result.ID, &result.Name, &result.ControlURL, &management, &result.sealedKey, &result.APIKeyExpiresAt,
		&result.MaxAccounts, &result.MaxNodes, &result.Isolation, &result.GrantsEnabled, &result.MaxActiveGrants,
		&result.Enabled, &result.Drain, &health, &hash, &pending, &result.AccountCount, &result.ReservedAccounts)
	result.ManagementURL, result.policyHash, result.policyPendingHash = management.String, hash.String, pending.String
	if err == nil {
		err = json.Unmarshal([]byte(health), &result.Health)
	}
	return result, err
}

func instance(ctx context.Context, db store.DBTX, id string) (storedInstance, error) {
	return scanInstance(db.QueryRowContext(ctx, instanceSelect+" WHERE h.id=?", id))
}

func instances(ctx context.Context, db store.DBTX) ([]storedInstance, error) {
	rows, err := db.QueryContext(ctx, instanceSelect+" ORDER BY h.id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []storedInstance{}
	for rows.Next() {
		item, err := scanInstance(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *Service) ListInstances(ctx context.Context) ([]Instance, error) {
	items, err := instances(ctx, s.db)
	if err != nil {
		return nil, err
	}
	result := make([]Instance, 0, len(items))
	for _, item := range items {
		result = append(result, item.Instance)
	}
	return result, nil
}

func instanceAAD(id string) []byte { return []byte("headscale:" + id) }

func (s *Service) client(item storedInstance) (headscale.Client, error) {
	key, err := s.cipher.Open(item.sealedKey, instanceAAD(item.ID))
	if err != nil {
		return headscale.Client{}, ErrManagementKey
	}
	defer clear(key)
	return headscale.New(item.origin(), string(key)), nil
}

func validateConfig(cfg InstanceConfig) (InstanceConfig, error) {
	var err error
	cfg.Name = strings.TrimSpace(cfg.Name)
	cfg.ControlURL, err = headscale.Origin(cfg.ControlURL)
	if err != nil {
		return cfg, err
	}
	if cfg.ManagementURL != "" {
		cfg.ManagementURL, err = headscale.Origin(cfg.ManagementURL)
		if err != nil {
			return cfg, err
		}
	}
	if cfg.Isolation == "" {
		cfg.Isolation = Explicit
	}
	if cfg.Name == "" || len(cfg.Name) > 120 || strings.ContainsFunc(cfg.Name, unicode.IsControl) ||
		cfg.MaxAccounts <= 0 || cfg.MaxNodes <= 0 || cfg.MaxActiveGrants < 0 ||
		(cfg.Isolation != Explicit && cfg.Isolation != AutogroupSelf) ||
		len(cfg.APIKey) > 512 || strings.ContainsFunc(cfg.APIKey, func(r rune) bool { return r < 33 || r > 126 }) {
		return cfg, errors.New("公共网络实例的字段无效")
	}
	return cfg, nil
}

func (s *Service) UpsertInstance(ctx context.Context, cfg InstanceConfig, confirmReplacePolicy bool) (Instance, error) {
	cfg, err := validateConfig(cfg)
	if err != nil {
		return Instance{}, err
	}
	s.changes.Lock()
	defer s.changes.Unlock()

	var old storedInstance
	if cfg.ID != "" {
		old, err = instance(ctx, s.db, cfg.ID)
		if err != nil {
			return Instance{}, err
		}
		if old.ControlURL != cfg.ControlURL || old.origin() != cfg.origin() {
			used, err := resourcesInUse(ctx, s.db, old.ID)
			if err != nil {
				return Instance{}, err
			}
			if used {
				return Instance{}, ErrInstanceInUse
			}
		}
	} else {
		var id [12]byte
		rand.Read(id[:])
		cfg.ID = hex.EncodeToString(id[:])
	}
	return s.saveInstanceLocked(ctx, cfg, old, confirmReplacePolicy)
}

// SetInstanceEnabled changes only availability, preserving the current settings and drain state.
func (s *Service) SetInstanceEnabled(ctx context.Context, id string, enabled bool) (Instance, error) {
	s.changes.Lock()
	defer s.changes.Unlock()
	old, err := instance(ctx, s.db, id)
	if err != nil {
		return Instance{}, err
	}
	cfg := InstanceConfig{Instance: old.Instance}
	cfg.Enabled = enabled
	return s.saveInstanceLocked(ctx, cfg, old, false)
}

func (s *Service) saveInstanceLocked(ctx context.Context, cfg InstanceConfig, old storedInstance, confirmReplacePolicy bool) (Instance, error) {
	// SetPublicNetworkPolicy holds the same lock. Reject before changing upstream access.
	if !cfg.Enabled && old.ID != "" {
		settings, err := config.Read(ctx, s.db)
		if err != nil {
			return Instance{}, err
		}
		if settings.PublicNetwork.Mode == wire.PublicNetworkModeFixed && settings.PublicNetwork.FixedNodeID == cfg.ID {
			return Instance{}, auth.Reject(wire.CodeNotAllowed, "该实例已设为公共网络固定节点，请先更改调度模式后再停用")
		}
	}
	var duplicate bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM hs_instances
		WHERE id<>? AND (control_url=? OR coalesce(management_url,control_url)=?))`,
		cfg.ID, cfg.ControlURL, cfg.origin()).Scan(&duplicate); err != nil {
		return Instance{}, err
	}
	if duplicate {
		return Instance{}, ErrManagementOrigin
	}

	candidate := storedInstance{Instance: cfg.Instance}
	if cfg.APIKey != "" {
		candidate.sealedKey = s.cipher.Seal([]byte(cfg.APIKey), instanceAAD(cfg.ID))
	} else if old.ID != "" && old.origin() == cfg.origin() {
		candidate.sealedKey = old.sealedKey
	} else {
		return Instance{}, errors.New("请提供该管理地址的 API Key")
	}
	client, err := s.client(candidate)
	if err != nil {
		return Instance{}, err
	}
	worker := s.worker(cfg.ID)
	worker.operation.Lock()
	defer worker.operation.Unlock()

	version, nodes, err := checkUpstream(ctx, client)
	if err != nil {
		return Instance{}, err
	}
	current, readErr := client.Policy(ctx)
	if readErr != nil && !errors.Is(readErr, headscale.ErrPolicyMissing) {
		return Instance{}, readErr
	}
	if readErr == nil {
		if current.UpdatedAt == nil {
			return Instance{}, ErrPolicyMode
		}
		if (old.origin() != cfg.origin() || !old.ownsPolicy(policyHash(current.Text))) && !confirmReplacePolicy {
			return Instance{}, ErrPolicyConfirmation
		}
	}
	users, err := s.policyUsers(ctx, cfg.Instance)
	if err != nil {
		return Instance{}, err
	}
	worker.mu.Lock()
	grants := append([]Grant(nil), worker.grants...)
	worker.mu.Unlock()
	if !cfg.GrantsEnabled || !cfg.Enabled {
		grants = nil
	} else if len(grants) > cfg.MaxActiveGrants {
		return Instance{}, ErrInstanceInUse
	}
	desired := makePolicy(cfg.Isolation, users, grants)
	if old.ID == "" || old.origin() != cfg.origin() || current.Text != desired {
		if old.ID != "" && old.origin() == cfg.origin() {
			var observed string
			if readErr == nil && old.ownsPolicy(policyHash(current.Text)) {
				observed = policyHash(current.Text)
			}
			if err := s.stagePolicy(ctx, cfg.ID, observed, policyHash(desired)); err != nil {
				return Instance{}, err
			}
		}
		if err := s.writePolicy(ctx, client, desired); err != nil {
			return Instance{}, err
		}
	}
	worker.mu.Lock()
	worker.appliedGrants = grants
	worker.mu.Unlock()
	cfg.AccountCount = old.AccountCount
	cfg.ReservedAccounts = old.ReservedAccounts
	cfg.Drain = old.Drain
	cfg.Health = Health{Version: version, Nodes: len(nodes), CheckedAt: s.clock.Now().Unix(), Orphans: old.Health.Orphans}
	rawHealth, err := json.Marshal(cfg.Health)
	if err != nil {
		return Instance{}, err
	}
	err = store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO hs_instances
			(id,name,control_url,management_url,api_key,api_key_expires_at,max_accounts,max_nodes,
			isolation,grants_enabled,max_active_grants,enabled,health_json,policy_hash)
			VALUES (?,?,?,nullif(?,''),?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(id) DO UPDATE SET name=excluded.name,control_url=excluded.control_url,management_url=excluded.management_url,
				api_key=excluded.api_key,api_key_expires_at=excluded.api_key_expires_at,max_accounts=excluded.max_accounts,
				max_nodes=excluded.max_nodes,isolation=excluded.isolation,grants_enabled=excluded.grants_enabled,
				max_active_grants=excluded.max_active_grants,enabled=excluded.enabled,health_json=excluded.health_json,
				policy_hash=excluded.policy_hash,policy_pending_hash=NULL`,
			cfg.ID, cfg.Name, cfg.ControlURL, cfg.ManagementURL, candidate.sealedKey, cfg.APIKeyExpiresAt, cfg.MaxAccounts,
			cfg.MaxNodes, cfg.Isolation, cfg.GrantsEnabled, cfg.MaxActiveGrants, cfg.Enabled, string(rawHealth), policyHash(desired))
		if err != nil {
			return err
		}
		return s.changed(ctx, tx, cfg.ID, old.Enabled != cfg.Enabled)
	})
	if err == nil && (!cfg.GrantsEnabled || !cfg.Enabled) {
		s.schedule(cfg.ID, nil, true)
	}
	return cfg.Instance, err
}

func checkUpstream(ctx context.Context, client headscale.Client) (string, []headscale.Node, error) {
	version, err := client.Version(ctx)
	if err != nil {
		return "", nil, err
	}
	if !headscale.SupportedVersion(version) {
		return "", nil, ErrUnsupportedVersion
	}
	nodes, err := client.Nodes(ctx, "")
	return version, nodes, err
}

func (s *Service) DeleteInstance(ctx context.Context, id string) error {
	s.changes.Lock()
	defer s.changes.Unlock()
	worker := s.worker(id)
	worker.operation.Lock()
	defer worker.operation.Unlock()
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		settings, err := config.Read(ctx, tx)
		if err != nil {
			return err
		}
		if settings.PublicNetwork.Mode == wire.PublicNetworkModeFixed && settings.PublicNetwork.FixedNodeID == id {
			return auth.Reject(wire.CodeNotAllowed, "该实例已设为公共网络固定节点，请先更改调度模式后再删除")
		}
		used, err := resourcesInUse(ctx, tx, id)
		if err != nil {
			return err
		}
		if used {
			return ErrInstanceInUse
		}
		result, err := tx.ExecContext(ctx, "DELETE FROM hs_instances WHERE id=?", id)
		if err != nil {
			return err
		}
		if rows, err := result.RowsAffected(); err != nil {
			return err
		} else if rows == 0 {
			return sql.ErrNoRows
		}
		return s.changed(ctx, tx, id, false)
	})
}

func resourcesInUse(ctx context.Context, db store.DBTX, id string) (bool, error) {
	var used bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM account_hs WHERE instance_id=?
		UNION ALL SELECT 1 FROM hs_cleanup WHERE instance_id=?
		UNION ALL SELECT 1 FROM hs_issued_keys WHERE instance_id=?
		UNION ALL SELECT 1 FROM hs_grants WHERE instance_id=?
		UNION ALL SELECT 1 FROM hs_migrations WHERE source_id=? OR target_id=?
		UNION ALL SELECT 1 FROM hs_migration_batches WHERE finished_at IS NULL AND (source_id=? OR target_id=?))`,
		id, id, id, id, id, id, id, id).Scan(&used)
	return used, err
}

func (s *Service) changed(ctx context.Context, tx *sql.Tx, id string, refreshDirectory bool) error {
	revision, err := bumpRevision(ctx, tx)
	if err != nil || s.events == nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT a.id,h.instance_id IS NOT NULL FROM accounts a
		LEFT JOIN account_hs h ON h.account_id=a.id AND h.instance_id=?
		WHERE h.instance_id IS NOT NULL OR (a.status='active' AND COALESCE(json_extract(a.perms_json,'$.platformNetwork'),1)=1
			AND EXISTS(SELECT 1 FROM devices d WHERE d.account_id=a.id AND d.status='active'
				AND EXISTS(SELECT 1 FROM json_each(d.caps_json) WHERE value=?)))`, id, wire.CapPublicNodes)
	if err != nil {
		return err
	}
	type recipient struct {
		id       string
		assigned bool
	}
	var accounts []recipient
	for rows.Next() {
		var account recipient
		if err := rows.Scan(&account.id, &account.assigned); err != nil {
			rows.Close()
			return err
		}
		accounts = append(accounts, account)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, account := range accounts {
		if err := s.events.Publish(ctx, tx, events.Notification{AccountID: account.id, Type: wire.EventLinesChanged, Data: wire.RevisionEvent{Rev: revision}}); err != nil {
			return err
		}
		if refreshDirectory && account.assigned {
			if err := s.events.Publish(ctx, tx, events.Notification{AccountID: account.id, Type: wire.EventDirectoryChanged}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) SetPublicNetworkPolicy(ctx context.Context, actor auth.Actor, policy wire.PublicNetworkPolicy) error {
	switch policy.Mode {
	case "", wire.PublicNetworkModeAuto:
		policy.Mode = wire.PublicNetworkModeAuto
		policy.FixedNodeID = ""
	case wire.PublicNetworkModeFixed:
		if !wire.ValidPublicNodeID(policy.FixedNodeID) {
			return auth.Reject(wire.CodeBadRequest, "请选择有效的固定公共网络节点")
		}
	default:
		return auth.Reject(wire.CodeBadRequest, "请选择有效的公共网络调度模式")
	}
	if !policy.Valid() {
		return auth.Reject(wire.CodeBadRequest, "公共网络调度策略无效")
	}
	s.changes.Lock()
	defer s.changes.Unlock()
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if policy.Mode == wire.PublicNetworkModeFixed {
			item, err := instance(ctx, tx, policy.FixedNodeID)
			if errors.Is(err, sql.ErrNoRows) {
				return auth.Reject(wire.CodeBadRequest, "指定的固定公共网络节点不存在")
			}
			if err != nil {
				return err
			}
			if !item.Enabled {
				return auth.Reject(wire.CodeBadRequest, "请先启用目标实例，再将其设为固定节点")
			}
		}
		if err := config.UpdateTx(ctx, tx, func(settings *config.Settings) error {
			settings.PublicNetwork = policy
			return nil
		}); err != nil {
			return err
		}
		revision, err := bumpRevision(ctx, tx)
		if err != nil {
			return err
		}
		if s.events != nil {
			rows, err := tx.QueryContext(ctx, `SELECT a.id FROM accounts a
				WHERE a.status='active' AND EXISTS(SELECT 1 FROM devices d WHERE d.account_id=a.id AND d.status='active')`)
			if err != nil {
				return err
			}
			var accounts []string
			for rows.Next() {
				var account string
				if err := rows.Scan(&account); err != nil {
					rows.Close()
					return err
				}
				accounts = append(accounts, account)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
			for _, account := range accounts {
				if err := s.events.Publish(ctx, tx, events.Notification{AccountID: account, Type: wire.EventLinesChanged, Data: wire.RevisionEvent{Rev: revision}}); err != nil {
					return err
				}
				if err := s.events.Publish(ctx, tx, events.Notification{AccountID: account, Type: wire.EventDirectoryChanged}); err != nil {
					return err
				}
			}
		}
		mode, fixedID, allowOverride := policy.Effective()
		return (audit.Log{Clock: s.clock}).Write(ctx, tx, audit.Entry{
			ActorKind: "admin", ActorID: actor.AccountID, Action: "admin.network.routing", Target: "public-network", IP: actor.IP,
			Detail: map[string]any{"mode": mode, "fixedNodeID": fixedID, "allowClientOverride": allowOverride},
		})
	})
}

func bumpRevision(ctx context.Context, db store.DBTX) (int64, error) {
	var revision int64
	err := db.QueryRowContext(ctx, `INSERT INTO meta(key,value) VALUES ('lines_rev','1')
		ON CONFLICT(key) DO UPDATE SET value=CAST(CAST(value AS INTEGER)+1 AS TEXT)
		RETURNING CAST(value AS INTEGER)`).Scan(&revision)
	return revision, err
}

func readRevision(ctx context.Context, db store.DBTX) (int64, error) {
	var value string
	err := db.QueryRowContext(ctx, "SELECT value FROM meta WHERE key='lines_rev'").Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(value, 10, 64)
}

func policyHash(policy string) string {
	sum := sha256.Sum256([]byte(policy))
	return hex.EncodeToString(sum[:])
}

func (s *Service) expiredKey(item Instance) bool {
	return item.APIKeyExpiresAt != nil && *item.APIKeyExpiresAt <= s.clock.Now().Unix()
}
