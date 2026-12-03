package organizations

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

func (s *Service) IssueGrant(ctx context.Context, actor auth.Actor, req wire.OrganizationGrantIssue) (wire.OrganizationGrant, error) {
	var grant wire.OrganizationGrant
	if !wire.ValidUUID(req.OrganizationID) || !wire.ValidUUID(req.MachineID) || req.Action != wire.OrganizationDesktopAction ||
		req.ExpectedAudience != "" && !wire.ValidDeviceUUID(req.ExpectedAudience) {
		return grant, invalid()
	}
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := auth.RequireActive(ctx, tx, actor); err != nil {
			return err
		}
		approval, approvalExpires, err := s.desktopAccess(ctx, tx, actor, req.OrganizationID, req.MachineID)
		if err != nil {
			return err
		}
		target, err := Machine(ctx, tx, req.OrganizationID, req.MachineID)
		if err != nil {
			return err
		}
		if target.DeviceUUID == actor.DeviceUUID || req.ExpectedAudience != "" && req.ExpectedAudience != target.DeviceUUID {
			return denied()
		}
		if err := rejectUnsupportedManagedHost(ctx, tx, target.OrganizationID, target.DeviceUUID); err != nil {
			return err
		}
		policy, err := sessionPolicy(ctx, tx, target)
		if err != nil {
			return err
		}
		if approval != "" || req.ExpectedAudience != "" || policy.DenyControl || policy.RequireWatermark || policy.DataRules != nil {
			var supportsGrant, supportsPolicy, supportsViewOnly bool
			if err := tx.QueryRowContext(ctx, `SELECT
				EXISTS(SELECT 1 FROM json_each(caps_json) WHERE value=?),
				EXISTS(SELECT 1 FROM json_each(caps_json) WHERE value=?),
				EXISTS(SELECT 1 FROM json_each(caps_json) WHERE value=?)
				FROM devices WHERE uuid=?`, wire.OrganizationHostCapability, wire.OrganizationPolicyCapability, wire.OrganizationViewOnlyCapability, target.DeviceUUID).
				Scan(&supportsGrant, &supportsPolicy, &supportsViewOnly); err != nil {
				return err
			}
			if !policy.SupportedBy(supportsPolicy, supportsViewOnly) || ((approval != "" || req.ExpectedAudience != "" || policy.DataRules != nil) && !supportsGrant) {
				return policyUnsupported()
			}
		}
		if policy.DataRules != nil {
			if req.DataRulesCapability != wire.OrganizationDataRulesCapability ||
				(policy.DataRules.IdleLockSeconds != 0 && req.IdleLockCapability != wire.OrganizationIdleLockCapability) {
				return viewerPolicyUnsupported()
			}
			if err := requireDataRulesViewer(ctx, tx, actor.DeviceUUID, policy.DataRules.IdleLockSeconds != 0); err != nil {
				return err
			}
		}
		var proof desktopProof
		if policy.DataRules != nil && policy.DataRules.VerifyViewer {
			proof, err = s.checkDesktopProof(ctx, tx, actor, target, "")
			if err != nil {
				return err
			}
		}
		grant.ID, err = auth.NewUUID()
		if err != nil {
			return err
		}
		grant.Token, err = auth.RandomToken()
		if err != nil {
			return err
		}
		grant.Audience = target.DeviceUUID
		grant.ExpiresAt = s.Clock.Now().Unix() + wire.OrganizationGrantSeconds
		if proof.Until != 0 {
			grant.ExpiresAt = min(grant.ExpiresAt, proof.Until)
			proof.Grant = grant.ID
			if err := saveDesktopProof(ctx, tx, actor.DeviceUUID, proof); err != nil {
				return err
			}
		}
		if approval != "" {
			grant.ExpiresAt = min(grant.ExpiresAt, approvalExpires)
			if grant.ExpiresAt <= s.Clock.Now().Unix() {
				return grantDenied()
			}
			if _, err := tx.ExecContext(ctx, "UPDATE organization_access_requests SET used_at=? WHERE id=?", s.Clock.Now().Unix(), approval); err != nil {
				return err
			}
			actor.IP = ""
		}
		digest, err := auth.TokenDigest(grant.Token)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO organization_grants
			(id,token_hash,organization_id,machine_id,audience,subject_account,subject_device,action,revision,machine_version,expires_at,access_request_id)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,NULLIF(?,''))`, grant.ID, digest, target.OrganizationID, target.MachineID, target.DeviceUUID,
			actor.AccountID, actor.DeviceUUID, req.Action, target.Revision, target.MachineVersion, grant.ExpiresAt, approval)
		if err != nil {
			return err
		}
		return s.grantAudit(ctx, tx, actor, "issued", grant.ID, target.OrganizationID, target.MachineID, approval)
	})
	return grant, err
}

// CheckGrant atomically consumes a bearer token on first presentation. Subsequent
// checks use the grant ID and require the same authenticated audience.
func (s *Service) CheckGrant(ctx context.Context, actor auth.Actor, req wire.OrganizationGrantCheck) (wire.OrganizationGrantLease, error) {
	var lease wire.OrganizationGrantLease
	claim := req.Token != ""
	if req.IdleChallenge != "" && (claim || !wire.ValidUUID(req.IdleChallenge)) {
		return lease, invalid()
	}
	if req.Action != wire.OrganizationDesktopAction ||
		claim && (req.ID != "" || !wire.ValidUUID(req.SubjectAccount) || !wire.ValidDeviceUUID(req.SubjectDevice)) ||
		!claim && (!wire.ValidUUID(req.ID) || req.SubjectAccount != "" || req.SubjectDevice != "") {
		return lease, invalid()
	}
	query := `SELECT id,organization_id,machine_id,subject_account,subject_device,revision,machine_version,expires_at,COALESCE(access_request_id,'')
		FROM organization_grants WHERE audience=? AND action=? AND revoked_at IS NULL AND `
	args := []any{actor.DeviceUUID, req.Action}
	if claim {
		digest, err := auth.TokenDigest(req.Token)
		if err != nil {
			return lease, invalid()
		}
		query += "token_hash=? AND subject_account=? AND subject_device=? AND claimed_at IS NULL"
		args = append(args, digest, req.SubjectAccount, req.SubjectDevice)
	} else {
		query += "id=? AND claimed_at IS NOT NULL"
		args = append(args, req.ID)
		if req.IdleChallenge != "" {
			query += " AND NOT EXISTS(SELECT 1 FROM audit WHERE action='organization.session.ended' AND correlation_id=organization_grants.id)"
		}
	}
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := auth.RequireActive(ctx, tx, actor); err != nil {
			return err
		}
		var org, machine, account, device, approval string
		var revision, version int64
		err := tx.QueryRowContext(ctx, query, args...).Scan(&lease.ID, &org, &machine, &account, &device,
			&revision, &version, &lease.ExpiresAt, &approval)
		if errors.Is(err, sql.ErrNoRows) {
			return grantDenied()
		}
		if err != nil {
			return err
		}
		target, err := Machine(ctx, tx, org, machine)
		if err != nil {
			return err
		}
		if target.DeviceUUID != actor.DeviceUUID || target.CustodianID != actor.AccountID ||
			target.Revision != revision || target.MachineVersion != version {
			return grantDenied()
		}
		if err := auth.RequireActive(ctx, tx, auth.Actor{AccountID: account, DeviceUUID: device}); err != nil {
			// Return a grant denial rather than reporting a host account/device failure.
			var failure auth.Failure
			if errors.As(err, &failure) {
				return grantDenied()
			}
			return err
		}
		now := s.Clock.Now()
		if approval != "" {
			var valid bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS("+accessScopeSQL+
				" AND p.id=? AND d.starts_at<=? AND d.ends_at>? AND p.expires_at>?)",
				approval, now.Unix(), now.Unix(), now.Unix()).Scan(&valid); err != nil {
				return err
			}
			if !valid {
				return grantDenied()
			}
			actor.IP = ""
		} else if req.IdleChallenge != "" {
			principal, err := Principal(ctx, tx, org, account)
			if err != nil {
				return err
			}
			if !principal.Role.Manages() {
				return grantDenied()
			}
		}
		lease.RemainingMillis = time.Unix(lease.ExpiresAt, 0).Sub(now).Milliseconds()
		if lease.RemainingMillis <= 0 || lease.RemainingMillis > wire.OrganizationGrantSeconds*1000 {
			return grantDenied()
		}
		policy, err := sessionPolicy(ctx, tx, target)
		if err != nil {
			return err
		}
		supportsRules := req.DataRulesCapability == wire.OrganizationDataRulesCapability && req.PolicyCapability == wire.OrganizationPolicyCapability
		if policy.DataRules != nil {
			if !supportsRules || (policy.DataRules.IdleLockSeconds != 0 && req.IdleLockCapability != wire.OrganizationIdleLockCapability) {
				return policyUnsupported()
			}
			if err := rejectUnsupportedManagedHost(ctx, tx, org, actor.DeviceUUID); err != nil {
				return err
			}
			if err := requireDataRulesViewer(ctx, tx, device, policy.DataRules.IdleLockSeconds != 0); err != nil {
				return err
			}
			if policy.DataRules.VerifyViewer {
				if _, err := s.checkDesktopProof(ctx, tx, auth.Actor{AccountID: account, DeviceUUID: device}, target, lease.ID); err != nil {
					return err
				}
			}
		}
		if policy.SupportedBy(req.PolicyCapability == wire.OrganizationPolicyCapability, req.PolicyCapability == wire.OrganizationViewOnlyCapability) {
			lease.Policy = &policy
		} else if policy.DenyControl || policy.RequireWatermark || policy.DataRules != nil {
			return policyUnsupported()
		}
		if req.IdleChallenge != "" {
			if policy.DataRules == nil || policy.DataRules.IdleLockSeconds == 0 {
				return grantDenied()
			}
			lease.IdleVerified, err = s.checkIdleLock(ctx, tx, lease.ID, req.IdleChallenge, lease.ExpiresAt, auth.Actor{AccountID: account, DeviceUUID: device})
			if err == nil && !lease.IdleVerified {
				lease.IdleRecovery = &wire.OrganizationIdleRecovery{OrganizationID: org, MachineID: machine,
					ViewerDevice: device, GrantID: lease.ID, Challenge: req.IdleChallenge}
			}
			return err
		}
		if !claim {
			return nil
		}
		if _, err := tx.ExecContext(ctx, "UPDATE organization_grants SET claimed_at=? WHERE id=?", now.Unix(), lease.ID); err != nil {
			return err
		}
		return s.grantAudit(ctx, tx, actor, "claimed", lease.ID, org, machine, approval)
	})
	return lease, err
}

func (s *Service) RevokeGrant(ctx context.Context, actor auth.Actor, req wire.OrganizationGrantRevoke) (wire.EmptyRequest, error) {
	var reply wire.EmptyRequest
	if !wire.ValidUUID(req.OrganizationID) || !wire.ValidUUID(req.ID) {
		return reply, invalid()
	}
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := auth.RequireActive(ctx, tx, actor); err != nil {
			return err
		}
		principal, err := Principal(ctx, tx, req.OrganizationID, actor.AccountID)
		if err != nil {
			return err
		}
		if !principal.Role.Manages() {
			return denied()
		}
		var machine string
		err = tx.QueryRowContext(ctx, `UPDATE organization_grants SET revoked_at=?
			WHERE id=? AND organization_id=? AND revoked_at IS NULL RETURNING machine_id`, s.Clock.Now().Unix(), req.ID, req.OrganizationID).Scan(&machine)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return s.grantAudit(ctx, tx, actor, "revoked", req.ID, req.OrganizationID, machine, "")
	})
	return reply, err
}

func grantDenied() error { return auth.Reject(wire.CodeDenied, "组织会话授权已失效") }

func (s *Service) grantAudit(ctx context.Context, tx *sql.Tx, actor auth.Actor, operation, id, org, machine, approval string) error {
	detail := map[string]any{"organizationId": org}
	if approval != "" {
		detail["accessRequestId"] = approval
	}
	if machine != "" {
		detail["machineId"] = machine
	}
	return s.Audit.Write(ctx, tx, audit.Entry{ActorKind: "device", ActorID: actor.DeviceUUID,
		AccountID: actor.AccountID, IP: actor.IP, Action: "organization.grant." + operation, Target: id, Detail: detail,
		OrganizationID: org, Outcome: "ok", CorrelationID: id, OrganizationResource: machine})
}

func policyUnsupported() error {
	return auth.Reject(wire.CodeOrganizationPolicyUnsupported, "被控端版本无法执行组织会话策略")
}
