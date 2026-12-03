package organizations

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/scim"
	"quietdesk/server/internal/store"
)

const inviteLifetime = 24 * time.Hour

func (s *Service) Write(ctx context.Context, actor auth.Actor, req wire.OrganizationWriteRequest) (wire.OrganizationWriteReply, error) {
	var reply wire.OrganizationWriteReply
	req.Name = strings.TrimSpace(req.Name)
	digest, err := validateWrite(req)
	if err != nil {
		return reply, err
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return reply, err
	}
	hash := sha256.Sum256(payload)
	err = store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := active(ctx, tx, actor); err != nil {
			return err
		}
		var previous []byte
		err := tx.QueryRowContext(ctx, `SELECT request_hash,result_id FROM organization_receipts WHERE account_id=? AND mutation_id=?`,
			actor.AccountID, req.MutationID).Scan(&previous, &reply.ID)
		if err == nil {
			if !bytes.Equal(previous, hash[:]) {
				return conflict("此操作编号已用于其他请求")
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		org, result, err := s.apply(ctx, tx, actor.AccountID, req, digest)
		if err != nil {
			return err
		}
		reply.ID = result
		if _, err := tx.ExecContext(ctx, `INSERT INTO organization_receipts(account_id,mutation_id,request_hash,result_id)
			VALUES(?,?,?,?)`, actor.AccountID, req.MutationID, hash[:], result); err != nil {
			return err
		}
		return s.Audit.Write(ctx, tx, audit.Entry{ActorKind: "account", ActorID: actor.AccountID, IP: actor.IP,
			AccountID: actor.AccountID, Action: "organization." + req.Action, Target: org,
			OrganizationID: org, Outcome: "ok", CorrelationID: req.MutationID, OrganizationResource: result,
			Detail: map[string]any{"resourceId": result}})
	})
	return reply, err
}

func validateWrite(req wire.OrganizationWriteRequest) ([]byte, error) {
	if !wire.ValidDeviceUUID(req.MutationID) {
		return nil, invalid()
	}
	global := req.Action == "create" || req.Action == "accept"
	if (global && req.OrganizationID != "") || (!global && !wire.ValidUUID(req.OrganizationID)) {
		return nil, invalid()
	}
	switch req.Action {
	case "create", "rename", "create-group", "rename-group":
		if !utf8.ValidString(req.Name) || len(req.Name) == 0 || utf8.RuneCountInString(req.Name) > 80 ||
			strings.ContainsFunc(req.Name, unicode.IsControl) {
			return nil, invalid()
		}
	}
	switch req.Action {
	case "create", "rename", "create-group", "leave", "issue-invite", "accept":
		if req.TargetID != "" {
			return nil, invalid()
		}
	case "issue-deployment-invite", "revoke-deployment-invite", "rename-group", "delete-group", "revoke-invite", "set-role", "remove-member", "transfer", "assign-machine", "move-machine", "release-machine":
		if !wire.ValidUUID(req.TargetID) {
			return nil, invalid()
		}
	default:
		return nil, invalid()
	}
	if req.GroupID != "" && ((req.Action != "move-machine" && req.Action != "issue-deployment-invite") || !wire.ValidUUID(req.GroupID)) {
		return nil, invalid()
	}
	if req.Action == "set-role" && req.Role != wire.OrganizationAdmin && req.Role != wire.OrganizationMember {
		return nil, invalid()
	}
	if req.Action == "issue-deployment-invite" {
		if req.GroupID == "" || req.MaxUses < 1 || req.MaxUses > 1000 || req.LifetimeMinutes < 1 || req.LifetimeMinutes > 1440 {
			return nil, invalid()
		}
	} else if req.MaxUses != 0 || req.LifetimeMinutes != 0 {
		return nil, invalid()
	}
	if req.Action == "issue-invite" || req.Action == "accept" || req.Action == "issue-deployment-invite" {
		digest, err := auth.TokenDigest(req.InviteCode)
		if err != nil {
			return nil, invalid()
		}
		return digest, nil
	}
	if req.InviteCode != "" {
		return nil, invalid()
	}
	return nil, nil
}

func (s *Service) apply(ctx context.Context, tx *sql.Tx, actor string, req wire.OrganizationWriteRequest, digest []byte) (string, string, error) {
	now := s.Clock.Now()
	if req.Action == "create" {
		id, err := auth.NewUUID()
		if err != nil {
			return "", "", err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO organizations(id,name,owner_id) VALUES(?,?,?)`, id, req.Name, actor); err != nil {
			return "", "", err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO organization_members VALUES(?,?,'member')`, id, actor)
		return id, id, err
	}
	if req.Action == "accept" {
		id, err := accept(ctx, tx, actor, digest, now.Unix())
		return id, id, err
	}
	org := req.OrganizationID
	p, err := Principal(ctx, tx, org, actor)
	if err != nil {
		return org, "", err
	}
	result, err := s.applyScoped(ctx, tx, actor, p, req, digest, now)
	return org, result, err
}

func (s *Service) applyScoped(ctx context.Context, tx *sql.Tx, actor string, p wire.Organization, req wire.OrganizationWriteRequest, digest []byte, now time.Time) (string, error) {
	org, target := p.ID, req.TargetID
	switch req.Action {
	case "leave":
		if p.Role == wire.OrganizationOwner {
			return "", conflict("请先向一名在用成员移交组织所有权")
		}
		return org, changed(ctx, tx, `DELETE FROM organization_members WHERE organization_id=? AND account_id=?`, org, actor)
	case "assign-machine":
		return target, assignMachine(ctx, tx, org, actor, target)
	case "release-machine":
		return target, changed(ctx, tx, `DELETE FROM organization_machines
			WHERE organization_id=? AND machine_id=? AND (custodian_id=? OR ?)`, org, target, actor, p.Role.Manages())
	}
	if !p.Role.Manages() {
		return "", denied()
	}
	switch req.Action {
	case "rename":
		return org, changed(ctx, tx, `UPDATE organizations SET name=? WHERE id=?`, req.Name, org)
	case "create-group":
		id, err := auth.NewUUID()
		if err != nil {
			return "", err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO organization_groups(organization_id,id,name) VALUES(?,?,?)`, org, id, req.Name)
		return id, err
	case "rename-group":
		return target, changed(ctx, tx, `UPDATE organization_groups SET name=? WHERE organization_id=? AND id=?`, req.Name, org, target)
	case "delete-group":
		if _, err := tx.ExecContext(ctx, `UPDATE organization_machines SET group_id=NULL WHERE organization_id=? AND group_id=?`, org, target); err != nil {
			return "", err
		}
		return target, changed(ctx, tx, `DELETE FROM organization_groups WHERE organization_id=? AND id=?`, org, target)
	case "move-machine":
		return target, changed(ctx, tx, `UPDATE organization_machines SET group_id=NULLIF(?,'')
			WHERE organization_id=? AND machine_id=? AND (?='' OR EXISTS(
				SELECT 1 FROM organization_groups WHERE organization_id=? AND id=?))`, req.GroupID, org, target, req.GroupID, org, req.GroupID)
	case "issue-deployment-invite":
		return issueDeploymentInvite(ctx, tx, req, digest, now.Unix())
	case "revoke-deployment-invite":
		return target, changed(ctx, tx, `UPDATE organization_deployment_invites SET revoked_at=COALESCE(revoked_at,?)
			WHERE organization_id=? AND id=?`, now.Unix(), org, target)
	case "issue-invite":
		id, err := auth.NewUUID()
		if err != nil {
			return "", err
		}
		var saved string
		err = tx.QueryRowContext(ctx, `INSERT INTO organization_invites(id,organization_id,token_hash,expires_at)
			VALUES(?,?,?,?) ON CONFLICT(token_hash) DO NOTHING RETURNING id`, id, org, digest, now.Add(inviteLifetime).Unix()).Scan(&saved)
		if errors.Is(err, sql.ErrNoRows) {
			return "", conflict("邀请码已被使用，请生成新的邀请码")
		}
		return saved, err
	case "revoke-invite":
		return target, changed(ctx, tx, `UPDATE organization_invites SET revoked_at=?
			WHERE organization_id=? AND id=? AND consumed_at IS NULL AND revoked_at IS NULL AND expires_at>?`, now.Unix(), org, target, now.Unix())
	case "remove-member":
		if p.OwnerID == target {
			return "", conflict("请先移交组织所有权")
		}
		return target, changed(ctx, tx, `DELETE FROM organization_members
			WHERE organization_id=? AND account_id=? AND (role='member' OR ?)`, org, target, p.Role == wire.OrganizationOwner)
	case "set-role", "transfer":
		if p.Role != wire.OrganizationOwner {
			return "", denied()
		}
		if target == actor {
			return "", conflict("当前所有者已拥有最高组织权限")
		}
		if req.Action == "transfer" || req.Role == wire.OrganizationAdmin {
			managed, err := scim.ManagedMembership(ctx, tx, org, target, false)
			if err != nil {
				return "", err
			}
			if managed {
				return "", conflict("目录管理的账号无法成为组织管理员")
			}
		}
		if req.Action == "set-role" {
			return target, changed(ctx, tx, `UPDATE organization_members SET role=? WHERE organization_id=? AND account_id=?`, req.Role, org, target)
		}
		if err := changed(ctx, tx, `UPDATE organizations SET owner_id=?,revision=revision+1 WHERE id=?
			AND EXISTS(SELECT 1 FROM organization_members m JOIN accounts a ON a.id=m.account_id
				WHERE m.organization_id=? AND m.account_id=? AND a.status='active')`, target, org, org, target); err != nil {
			return "", err
		}
		return target, changed(ctx, tx, `UPDATE organization_members SET role='admin' WHERE organization_id=? AND account_id=?`, org, actor)
	}
	return "", invalid()
}

func accept(ctx context.Context, tx *sql.Tx, account string, digest []byte, now int64) (string, error) {
	var org string
	err := tx.QueryRowContext(ctx, `SELECT organization_id FROM organization_invites
		WHERE token_hash=? AND expires_at>? AND consumed_at IS NULL AND revoked_at IS NULL`, digest, now).Scan(&org)
	if errors.Is(err, sql.ErrNoRows) {
		return "", auth.Reject(wire.CodeTokenInvalid, "邀请码无效、已使用或已过期")
	}
	if err != nil {
		return "", err
	}
	disabled, err := scim.ManagedMembership(ctx, tx, org, account, true)
	if err != nil {
		return "", err
	}
	if disabled {
		return "", denied()
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO organization_members(organization_id,account_id,role)
		VALUES(?,?,'member') ON CONFLICT DO NOTHING`, org, account)
	if err != nil {
		return "", err
	}
	count, err := result.RowsAffected()
	if err != nil || count == 0 {
		// An existing member does not spend the invite.
		return org, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE organization_invites SET consumed_at=? WHERE token_hash=?`, now, digest)
	return org, err
}

func assignMachine(ctx context.Context, tx *sql.Tx, org, account, machine string) error {
	var assigned string
	err := tx.QueryRowContext(ctx, `INSERT INTO organization_machines(machine_id,organization_id,custodian_id)
		SELECT m.id,?,m.account_id FROM managed_machines m JOIN devices d ON d.uuid=m.device_uuid
		WHERE m.id=? AND m.account_id=? AND m.state='bound' AND d.status='active'
		ON CONFLICT(machine_id) DO NOTHING RETURNING machine_id`, org, machine, account).Scan(&assigned)
	if err == nil {
		if err := checkAssignedManagedHost(ctx, tx, org, assigned); err != nil {
			return err
		}
		return rememberManagedHosts(ctx, tx, org)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return conflict("仅可加入当前账号尚未加入组织的已绑定设备")
}

func changed(ctx context.Context, tx *sql.Tx, query string, args ...any) error {
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return found(sql.ErrNoRows)
	}
	return err
}
