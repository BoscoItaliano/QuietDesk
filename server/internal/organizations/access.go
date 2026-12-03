package organizations

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

type Delegation struct {
	ID, GroupID, AccountID, DeviceUUID, Source string
	StartsAt, EndsAt                           int64
	Revoked, Expired                           bool
}

type AccessRequest struct {
	ID, MachineID, MachineName, AccountID, DeviceUUID, Source, State string
	ExpiresAt, PolicyRevision                                        int64
	Used                                                             bool
}

type AccessPage struct {
	HostAccessRequired          bool
	DataRules                   *wire.OrganizationDataRules
	PolicyRevision              int64
	DesktopPasskeyEnabled       bool
	Organization                wire.Organization
	Delegations                 []Delegation
	Requests                    []AccessRequest
	DelegationNext, RequestNext string
}

func (s *Service) CreateDelegation(ctx context.Context, actor auth.Actor, org string, d Delegation) error {
	prefix, err := netip.ParsePrefix(d.Source)
	now := s.Clock.Now().Unix()
	if err != nil || prefix.Bits() == 0 || prefix.Addr().Is4In6() ||
		!wire.ValidUUID(org) || !wire.ValidUUID(d.GroupID) || !wire.ValidUUID(d.AccountID) ||
		!wire.ValidDeviceUUID(d.DeviceUUID) || d.StartsAt < now-60 || d.EndsAt <= max(now, d.StartsAt) || d.EndsAt > now+30*86400 {
		return invalid()
	}
	id, err := auth.NewUUID()
	if err != nil {
		return err
	}
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := requirePolicyManager(ctx, tx, actor, org); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO organization_delegations
			(id,organization_id,group_id,account_id,device_uuid,device_key,source_prefix,starts_at,ends_at)
			SELECT ?,g.organization_id,g.id,a.id,d.uuid,d.sign_pub,?,?,? FROM organization_groups g
			JOIN devices d ON d.uuid=? AND d.status='active'
			JOIN accounts a ON a.id=d.account_id AND a.id=? AND a.status='active'
			WHERE g.organization_id=? AND g.id=? AND NOT EXISTS (
				SELECT 1 FROM organization_members WHERE organization_id=g.organization_id AND account_id=a.id)`,
			id, prefix.Masked().String(), d.StartsAt, d.EndsAt, d.DeviceUUID, d.AccountID, org, d.GroupID)
		if err := accessChanged(res, err); err != nil {
			return err
		}
		return s.accessAudit(ctx, tx, actor, org, id, d.GroupID, "delegated", 0)
	})
}

func (s *Service) RevokeDelegation(ctx context.Context, actor auth.Actor, org, id string) error {
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := requirePolicyManager(ctx, tx, actor, org); err != nil {
			return err
		}
		var group string
		err := tx.QueryRowContext(ctx, `UPDATE organization_delegations SET revoked_at=?
			WHERE organization_id=? AND id=? AND revoked_at IS NULL RETURNING group_id`,
			s.Clock.Now().Unix(), org, id).Scan(&group)
		if err != nil {
			return found(err)
		}
		return s.accessAudit(ctx, tx, actor, org, id, group, "delegation_revoked", 0)
	})
}

func (s *Service) RequestAccess(ctx context.Context, actor auth.Actor, org, delegation, machine string, minutes int64) error {
	if !wire.ValidUUID(org) || !wire.ValidUUID(delegation) || !wire.ValidUUID(machine) || minutes < 1 || minutes > 60 {
		return invalid()
	}
	id, err := auth.NewUUID()
	if err != nil {
		return err
	}
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := active(ctx, tx, actor); err != nil {
			return err
		}
		now := s.Clock.Now().Unix()
		// Resolve the machine through the exact delegation before returning any resource details.
		var policyRevision int64
		err := tx.QueryRowContext(ctx, `INSERT INTO organization_access_requests
			(id,delegation_id,machine_id,machine_version,org_revision,policy_revision,action,expires_at,state)
			SELECT ?,d.id,m.id,m.version,o.revision,o.policy_revision,?,MIN(d.ends_at,?), 'pending'
			FROM organization_delegations d JOIN organizations o ON o.id=d.organization_id
			JOIN organization_machines r ON r.organization_id=d.organization_id AND r.group_id=d.group_id
			JOIN managed_machines m ON m.id=r.machine_id AND m.state='bound'
			WHERE d.organization_id=? AND d.id=? AND d.account_id=? AND m.id=?
			AND d.revoked_at IS NULL AND d.ends_at>? AND d.starts_at<?
			AND NOT EXISTS (SELECT 1 FROM organization_members WHERE organization_id=d.organization_id AND account_id=d.account_id)
			AND NOT EXISTS (SELECT 1 FROM organization_access_requests p WHERE p.delegation_id=d.id
				AND p.machine_id=m.id AND p.org_revision=o.revision AND p.policy_revision=o.policy_revision AND p.machine_version=m.version
				AND p.expires_at>? AND p.used_at IS NULL AND p.state IN ('pending','approved'))
			RETURNING policy_revision`,
			id, wire.OrganizationDesktopAction, now+minutes*60, org, delegation, actor.AccountID, machine, now, now+minutes*60, now).Scan(&policyRevision)
		if errors.Is(err, sql.ErrNoRows) {
			return auth.Reject(wire.CodeDenied, "设备不在委派范围内、委派已失效或已有有效申请")
		}
		if err != nil {
			return err
		}
		return s.accessAudit(ctx, tx, actor, org, id, machine, "requested", policyRevision)
	})
}

func (s *Service) ReviewAccess(ctx context.Context, actor auth.Actor, org, id, decision string) error {
	if !wire.ValidUUID(org) || !wire.ValidUUID(id) || (decision != "approved" && decision != "rejected" && decision != "revoked") {
		return invalid()
	}
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := requirePolicyManager(ctx, tx, actor, org); err != nil {
			return err
		}
		now := s.Clock.Now().Unix()
		var machine string
		var policyVersion int64
		err := tx.QueryRowContext(ctx, `UPDATE organization_access_requests AS p SET state=?1,
			reviewed_by=CASE WHEN ?1='revoked' THEN reviewed_by ELSE ?2 END
			WHERE p.id=?3 AND EXISTS (SELECT 1 FROM organization_delegations d
			JOIN organizations o ON o.id=d.organization_id
			WHERE d.id=p.delegation_id AND d.organization_id=?4 AND d.account_id<>?2
			AND (?1='revoked' OR p.state='pending' AND p.expires_at>?5 AND d.revoked_at IS NULL
				AND d.ends_at>?5 AND o.revision=p.org_revision AND o.policy_revision=p.policy_revision
				AND EXISTS(SELECT 1 FROM organization_machines r JOIN managed_machines m ON m.id=r.machine_id
					WHERE r.organization_id=d.organization_id AND r.group_id=d.group_id AND m.id=p.machine_id
					AND m.version=p.machine_version AND m.state='bound')))
			AND (?1<>'revoked' OR p.state IN ('pending','approved'))
			RETURNING machine_id, policy_revision`, decision, actor.AccountID, id, org, now).Scan(&machine, &policyVersion)
		if errors.Is(err, sql.ErrNoRows) {
			return conflict("审批已处理、过期或策略已变化，请刷新")
		}
		if err != nil {
			return err
		}
		return s.accessAudit(ctx, tx, actor, org, id, machine, decision, policyVersion)
	})
}

func accessChanged(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return denied()
	}
	return err
}

func (s *Service) accessAudit(ctx context.Context, tx *sql.Tx, actor auth.Actor, org, id, resource, outcome string, revision int64) error {
	return s.Audit.Write(ctx, tx, audit.Entry{ActorKind: "account", ActorID: actor.AccountID, AccountID: actor.AccountID,
		OrganizationID: org, OrganizationResource: resource, CorrelationID: id,
		Action: "organization.access." + outcome, Outcome: outcome, Detail: map[string]any{"policyRevision": revision}})
}

// desktopAccess checks the signed request's device identity and observed ingress address.
func (s *Service) desktopAccess(ctx context.Context, tx *sql.Tx, actor auth.Actor, org, machine string) (request string, expires int64, err error) {
	principal, err := Principal(ctx, tx, org, actor.AccountID)
	if err == nil && principal.Role.Manages() {
		required, policyErr := hostAccessRequired(ctx, tx, org)
		if policyErr != nil || !required {
			return "", 0, policyErr
		}
	}
	var failure auth.Failure
	if err != nil && !errors.As(err, &failure) {
		return "", 0, err
	}
	if errors.As(err, &failure) {
		if _, err := delegatedPrincipal(ctx, tx, org, actor.AccountID, s.Clock.Now().Unix()); err != nil {
			return "", 0, err
		}
	}
	addr, _ := netip.ParseAddr(actor.IP)
	now := s.Clock.Now().Unix()
	rows, err := tx.QueryContext(ctx, accessScopeSQL+`
		AND d.organization_id=? AND p.machine_id=? AND d.account_id=? AND d.device_uuid=?
		AND p.used_at IS NULL AND d.starts_at<=? AND d.ends_at>? AND p.expires_at>?
		ORDER BY p.expires_at,p.id`, org, machine, actor.AccountID, actor.DeviceUUID, now, now, now)
	if err != nil {
		return "", 0, err
	}
	defer rows.Close()
	wrongSource := false
	for rows.Next() {
		var source string
		if err := rows.Scan(&request, &expires, &source); err != nil {
			return "", 0, err
		}
		prefix, err := netip.ParsePrefix(source)
		if err != nil {
			return "", 0, err
		}
		if prefix.Contains(addr.Unmap()) {
			return request, expires, nil
		}
		wrongSource = true
	}
	if err := rows.Err(); err != nil {
		return "", 0, err
	}
	if wrongSource {
		return "", 0, auth.Reject(wire.CodeDenied, "访问来源不符合审批条件")
	}
	return "", 0, auth.Reject(wire.CodeDenied, "此设备需要当前有效的组织审批")
}

// The host's address is not the viewer's address. Renewals re-evaluate revocable
// conditions while the original signed ingress check is bounded by the grant.
const accessScopeSQL = `SELECT p.id,MIN(p.expires_at,d.ends_at),d.source_prefix
	FROM organization_access_requests p JOIN organization_delegations d ON d.id=p.delegation_id
	JOIN organizations o ON o.id=d.organization_id
	JOIN organization_machines r ON r.organization_id=d.organization_id AND r.group_id=d.group_id AND r.machine_id=p.machine_id
	JOIN managed_machines m ON m.id=r.machine_id AND m.version=p.machine_version AND m.state='bound'
	JOIN devices v ON v.uuid=d.device_uuid AND v.account_id=d.account_id AND v.sign_pub=d.device_key AND v.status='active'
	JOIN accounts a ON a.id=d.account_id AND a.status='active'
	JOIN organization_members reviewer ON reviewer.organization_id=d.organization_id AND reviewer.account_id=p.reviewed_by
	JOIN accounts approver ON approver.id=reviewer.account_id AND approver.status='active'
	WHERE p.state='approved' AND d.revoked_at IS NULL AND p.org_revision=o.revision AND p.policy_revision=o.policy_revision
	AND (reviewer.role='admin' OR o.owner_id=reviewer.account_id)
	AND NOT EXISTS(SELECT 1 FROM organization_members subject
		WHERE subject.organization_id=d.organization_id AND subject.account_id=d.account_id)`

func (s *Service) ReadAccess(ctx context.Context, actor auth.Actor, org, afterDelegation, afterRequest string) (AccessPage, error) {
	var page AccessPage
	if !wire.ValidUUID(org) || afterDelegation != "" && !wire.ValidUUID(afterDelegation) || afterRequest != "" && !wire.ValidUUID(afterRequest) {
		return page, invalid()
	}
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := active(ctx, tx, actor); err != nil {
			return err
		}
		var err error
		page.Organization, err = Principal(ctx, tx, org, actor.AccountID)
		if err != nil {
			var failure auth.Failure
			if !errors.As(err, &failure) {
				return err
			}
			page.Organization, err = delegatedPrincipal(ctx, tx, org, actor.AccountID, s.Clock.Now().Unix())
		}
		if err != nil {
			return err
		}
		if !page.Organization.Role.Manages() && page.Organization.Role != wire.OrganizationTechnician {
			return denied()
		}
		page.DataRules, err = dataRules(ctx, tx, org)
		if err != nil {
			return err
		}
		manager := page.Organization.Role.Manages()
		if err := tx.QueryRowContext(ctx, "SELECT policy_revision,desktop_passkey_enabled FROM organizations WHERE id=?", org).Scan(&page.PolicyRevision, &page.DesktopPasskeyEnabled); err != nil {
			return err
		}
		if manager {
			page.HostAccessRequired, err = hostAccessRequired(ctx, tx, org)
			if err != nil {
				return err
			}
		}
		rows, err := tx.QueryContext(ctx, `SELECT id,group_id,account_id,device_uuid,source_prefix,starts_at,ends_at,revoked_at IS NOT NULL,ends_at<=?
			FROM organization_delegations WHERE organization_id=? AND id>? AND (? OR account_id=?)
			ORDER BY id LIMIT ?`, s.Clock.Now().Unix(), org, afterDelegation, manager, actor.AccountID, PageSize+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if len(page.Delegations) == PageSize {
				page.DelegationNext = page.Delegations[PageSize-1].ID
				break
			}
			var d Delegation
			if err := rows.Scan(&d.ID, &d.GroupID, &d.AccountID, &d.DeviceUUID, &d.Source, &d.StartsAt, &d.EndsAt, &d.Revoked, &d.Expired); err != nil {
				return err
			}
			page.Delegations = append(page.Delegations, d)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		rows, err = tx.QueryContext(ctx, `SELECT p.id,p.machine_id,COALESCE(v.name,''),d.account_id,d.device_uuid,d.source_prefix,
			CASE WHEN d.revoked_at IS NOT NULL THEN 'revoked'
			WHEN p.state IN ('pending','approved') AND p.expires_at<=? THEN 'expired'
			WHEN p.state IN ('pending','approved') AND (p.policy_revision<>o.policy_revision OR p.org_revision<>o.revision
				OR p.machine_version<>m.version) THEN 'stale' ELSE p.state END,
			p.expires_at,p.policy_revision,p.used_at IS NOT NULL
			FROM organization_access_requests p JOIN organization_delegations d ON d.id=p.delegation_id
			JOIN organizations o ON o.id=d.organization_id JOIN managed_machines m ON m.id=p.machine_id
			LEFT JOIN organization_machines r ON r.organization_id=d.organization_id AND r.machine_id=m.id
			LEFT JOIN devices v ON r.machine_id IS NOT NULL AND v.uuid=m.device_uuid
			WHERE d.organization_id=? AND p.id>? AND (? OR d.account_id=?) ORDER BY p.id LIMIT ?`,
			s.Clock.Now().Unix(), org, afterRequest, manager, actor.AccountID, PageSize+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if len(page.Requests) == PageSize {
				page.RequestNext = page.Requests[PageSize-1].ID
				break
			}
			var p AccessRequest
			if err := rows.Scan(&p.ID, &p.MachineID, &p.MachineName, &p.AccountID, &p.DeviceUUID, &p.Source, &p.State, &p.ExpiresAt, &p.PolicyRevision, &p.Used); err != nil {
				return err
			}
			page.Requests = append(page.Requests, p)
		}
		return rows.Err()
	})
	return page, err
}

func delegatedPrincipal(ctx context.Context, tx *sql.Tx, org, account string, now int64) (wire.Organization, error) {
	p := wire.Organization{Role: wire.OrganizationTechnician}
	err := tx.QueryRowContext(ctx, `SELECT o.id,o.name,o.revision FROM organizations o WHERE o.id=? AND EXISTS (
		SELECT 1 FROM organization_delegations d WHERE d.organization_id=o.id AND d.account_id=? AND
		d.revoked_at IS NULL AND d.ends_at>?)`, org, account, now).Scan(&p.ID, &p.Name, &p.Revision)
	return p, found(err)
}
