package organizations

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

type IntegrationScope int

const (
	IntegrationDeviceRead IntegrationScope = 1 << iota
	IntegrationAssistCreate
	IntegrationAssistRead
	IntegrationAssistRevoke
)

var integrationScopeNames = []string{"devices:read", "assist:create", "assist:read", "assist:revoke"}

func (s IntegrationScope) String() string {
	var names []string
	for i, name := range integrationScopeNames {
		if s&(1<<i) != 0 {
			names = append(names, name)
		}
	}
	return strings.Join(names, ", ")
}

type IntegrationKey struct {
	ID, Machine, Secret string
	Scopes              IntegrationScope
	ExpiresAt           int64
}

type IntegrationRequest struct {
	ID        string `json:"id"`
	Machine   string `json:"deviceId"`
	Reason    string `json:"reason"`
	State     string `json:"state"`
	ExpiresAt int64  `json:"expiresAt"`
}

type IntegrationReceipt struct {
	ID        string `json:"id"`
	ExpiresAt int64  `json:"expiresAt"`
}

type IntegrationDevice struct {
	ID     string `json:"id"`
	Online bool   `json:"online"`
}

type IntegrationConsole struct {
	Manager  bool
	Keys     []IntegrationKey
	Requests []IntegrationRequest
}

const integrationTenantLimit = 10
const integrationRequestLimit = 32

func (s *Service) IssueIntegrationKey(ctx context.Context, actor, org, machine string, names []string, minutes int) (IntegrationKey, error) {
	var key IntegrationKey
	for _, name := range names {
		var scope IntegrationScope
		for i, candidate := range integrationScopeNames {
			if name == candidate {
				scope = 1 << i
				break
			}
		}
		if scope == 0 || key.Scopes&scope != 0 {
			return key, invalid()
		}
		key.Scopes |= scope
	}
	if !wire.ValidUUID(machine) || key.Scopes == 0 || minutes < 1 || minutes > 60 {
		return key, invalid()
	}
	key.Machine = machine
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := requireManager(ctx, tx, org, actor); err != nil {
			return err
		}
		if _, err := Machine(ctx, tx, org, machine); err != nil {
			return err
		}
		now := s.Clock.Now().Unix()
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM organization_integration_keys
			WHERE organization_id=? AND expires_at>?`, org, now).Scan(&count); err != nil {
			return err
		}
		if count >= integrationTenantLimit {
			return conflict("已达到集成令牌签发上限，请等待已有令牌到期")
		}
		var err error
		key.ID, err = auth.NewUUID()
		if err != nil {
			return err
		}
		key.Secret, err = auth.RandomToken()
		if err != nil {
			return err
		}
		digest, err := auth.TokenDigest(key.Secret)
		if err != nil {
			return err
		}
		key.ExpiresAt = now + int64(minutes)*60
		_, err = tx.ExecContext(ctx, `INSERT INTO organization_integration_keys
			(id,organization_id,machine_id,account_id,token_hash,scopes,expires_at)
			VALUES(?,?,?,?,?,?,?)`, key.ID, org, machine, actor, digest, key.Scopes, key.ExpiresAt)
		if err != nil {
			return err
		}
		return s.integrationAudit(ctx, tx, org, "account", actor, key.ID, "key.issued")
	})
	return key, err
}

func (s *Service) RevokeIntegrationKey(ctx context.Context, actor, org, id string) error {
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := requireManager(ctx, tx, org, actor); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE organization_integration_keys SET revoked_at=?
			WHERE organization_id=? AND id=? AND revoked_at IS NULL`, s.Clock.Now().Unix(), org, id)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		return s.integrationAudit(ctx, tx, org, "account", actor, id, "key.revoked")
	})
}

func (s *Service) integrationKey(ctx context.Context, tx *sql.Tx, org, machine, header string, scope IntegrationScope) (IntegrationKey, error) {
	var key IntegrationKey
	raw, ok := strings.CutPrefix(header, "Bearer ")
	digest, err := auth.TokenDigest(raw)
	if !ok || err != nil {
		return key, denied()
	}
	var issuer string
	err = tx.QueryRowContext(ctx, `SELECT id,account_id,expires_at FROM organization_integration_keys
		WHERE organization_id=? AND machine_id=? AND token_hash=? AND (scopes & ?) != 0
			AND revoked_at IS NULL AND expires_at>?`,
		org, machine, digest, scope, s.Clock.Now().Unix()).Scan(&key.ID, &issuer, &key.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return key, denied()
	}
	if err != nil {
		return key, err
	}
	if err := requireManager(ctx, tx, org, issuer); err != nil {
		return key, err
	}
	_, err = Machine(ctx, tx, org, machine)
	key.Machine = machine
	return key, err
}

func (s *Service) ReadIntegrationDevice(ctx context.Context, org, machine, header string) (IntegrationDevice, error) {
	status := IntegrationDevice{ID: machine}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return status, err
	}
	defer tx.Rollback()
	if _, err := s.integrationKey(ctx, tx, org, machine, header, IntegrationDeviceRead); err != nil {
		return status, err
	}
	err = tx.QueryRowContext(ctx, `SELECT online_until>? FROM managed_machines WHERE id=?`,
		s.Clock.Now().Unix(), machine).Scan(&status.Online)
	return status, err
}

func (s *Service) CreateIntegrationRequest(ctx context.Context, org, machine, header, mutation, reason string) (IntegrationReceipt, error) {
	var receipt IntegrationReceipt
	if !wire.ValidUUID(mutation) || (reason != "connectivity" && reason != "guided-review") {
		return receipt, invalid()
	}
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		key, err := s.integrationKey(ctx, tx, org, machine, header, IntegrationAssistCreate)
		if err != nil {
			return err
		}
		receipt.ExpiresAt = key.ExpiresAt
		var previousReason string
		err = tx.QueryRowContext(ctx, `SELECT id,reason FROM organization_integration_requests
			WHERE key_id=? AND mutation=?`, key.ID, mutation).Scan(&receipt.ID, &previousReason)
		if err == nil && previousReason != reason {
			return conflict("幂等键已用于不同请求")
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM organization_integration_requests WHERE key_id=?`, key.ID).Scan(&count); err != nil {
			return err
		}
		if count >= integrationRequestLimit {
			return conflict("已达到此集成令牌的请求数量上限")
		}
		receipt.ID, err = auth.NewUUID()
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO organization_integration_requests(id,key_id,mutation,reason)
			VALUES(?,?,?,?)`, receipt.ID, key.ID, mutation, reason)
		if err != nil {
			return err
		}
		return s.integrationAudit(ctx, tx, org, "integration", key.ID, receipt.ID, "request.created")
	})
	return receipt, err
}

func (s *Service) IntegrationRequestStatus(ctx context.Context, org, machine, header, id string, revoke bool) (IntegrationRequest, error) {
	var request IntegrationRequest
	scope := IntegrationAssistRead
	if revoke {
		scope = IntegrationAssistRevoke
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: !revoke})
	if err != nil {
		return request, err
	}
	defer tx.Rollback()
	key, err := s.integrationKey(ctx, tx, org, machine, header, scope)
	if err != nil {
		return request, err
	}
	request.ID, request.Machine, request.ExpiresAt = id, machine, key.ExpiresAt
	err = tx.QueryRowContext(ctx, `SELECT reason,state FROM organization_integration_requests WHERE key_id=? AND id=?`,
		key.ID, id).Scan(&request.Reason, &request.State)
	if err != nil {
		return request, found(err)
	}
	if !revoke || request.State == "revoked" {
		return request, nil
	}
	if err := s.changeIntegrationRequest(ctx, tx, org, "integration", key.ID, &request, "revoked"); err != nil {
		return request, err
	}
	return request, tx.Commit()
}

func (s *Service) changeIntegrationRequest(ctx context.Context, tx *sql.Tx, org, kind, actor string, request *IntegrationRequest, state string) error {
	if request.State == state {
		return nil
	}
	if request.State != "pending" && !(request.State == "approved" && state == "revoked") {
		return conflict("协助请求已处理")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE organization_integration_requests SET state=? WHERE id=?`, state, request.ID); err != nil {
		return err
	}
	request.State = state
	return s.integrationAudit(ctx, tx, org, kind, actor, request.ID, "request."+state)
}

func (s *Service) integrationAudit(ctx context.Context, tx *sql.Tx, org, kind, actor, target, operation string) error {
	entry := audit.Entry{ActorKind: kind, ActorID: actor, OrganizationID: org,
		Target: target, OrganizationResource: target, CorrelationID: target, Action: "organization.integration." + operation, Outcome: "ok"}
	if kind == "account" {
		entry.AccountID = actor
	}
	return s.Audit.Write(ctx, tx, entry)
}

const integrationReviewJoin = ` FROM organization_integration_requests q
	JOIN organization_integration_keys k ON k.id=q.key_id
	JOIN organization_machines r ON r.machine_id=k.machine_id AND r.organization_id=k.organization_id
	JOIN managed_machines m ON m.id=r.machine_id AND m.state='bound'
	JOIN devices d ON d.uuid=m.device_uuid AND d.status='active'
	JOIN organization_members issuer ON issuer.organization_id=k.organization_id AND issuer.account_id=k.account_id
	JOIN accounts a ON a.id=issuer.account_id AND a.status='active'
	JOIN organizations o ON o.id=k.organization_id
	WHERE k.organization_id=? AND r.custodian_id=? AND k.revoked_at IS NULL AND k.expires_at>?
		AND (issuer.role='admin' OR o.owner_id=issuer.account_id)`

const integrationReviewFields = `SELECT q.id,k.machine_id,q.reason,q.state,k.expires_at`

func (s *Service) ReadIntegrationConsole(ctx context.Context, org, actor string) (IntegrationConsole, error) {
	var view IntegrationConsole
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return view, err
	}
	defer tx.Rollback()
	principal, err := Principal(ctx, tx, org, actor)
	if err != nil {
		return view, err
	}
	view.Manager = principal.Role.Manages()
	now := s.Clock.Now().Unix()
	if view.Manager {
		rows, err := tx.QueryContext(ctx, `SELECT id,machine_id,scopes,expires_at FROM organization_integration_keys
			WHERE organization_id=? AND revoked_at IS NULL AND expires_at>? ORDER BY expires_at,id`, org, now)
		if err != nil {
			return view, err
		}
		defer rows.Close()
		for rows.Next() {
			var key IntegrationKey
			if err := rows.Scan(&key.ID, &key.Machine, &key.Scopes, &key.ExpiresAt); err != nil {
				return view, err
			}
			view.Keys = append(view.Keys, key)
		}
		if err := rows.Err(); err != nil {
			return view, err
		}
	}
	rows, err := tx.QueryContext(ctx, integrationReviewFields+integrationReviewJoin+`
		ORDER BY CASE WHEN q.state='pending' THEN 0 ELSE 1 END,k.expires_at,q.id`, org, actor, now)
	if err != nil {
		return view, err
	}
	defer rows.Close()
	for rows.Next() {
		var request IntegrationRequest
		if err := rows.Scan(&request.ID, &request.Machine, &request.Reason, &request.State, &request.ExpiresAt); err != nil {
			return view, err
		}
		view.Requests = append(view.Requests, request)
	}
	return view, rows.Err()
}

func (s *Service) ReviewIntegrationRequest(ctx context.Context, org, actor, id, state string) error {
	if state != "approved" && state != "rejected" && state != "revoked" {
		return invalid()
	}
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if _, err := Principal(ctx, tx, org, actor); err != nil {
			return err
		}
		var request IntegrationRequest
		err := tx.QueryRowContext(ctx, integrationReviewFields+integrationReviewJoin+` AND q.id=?`,
			org, actor, s.Clock.Now().Unix(), id).Scan(&request.ID, &request.Machine, &request.Reason, &request.State, &request.ExpiresAt)
		if err != nil {
			return found(err)
		}
		return s.changeIntegrationRequest(ctx, tx, org, "account", actor, &request, state)
	})
}
