package organizations

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

func sessionPolicy(ctx context.Context, tx *sql.Tx, target Resource) (wire.OrganizationSessionPolicy, error) {
	policy := wire.OrganizationSessionPolicy{Sources: []wire.OrganizationPolicySource{}}
	var err error
	policy.DataRules, err = dataRules(ctx, tx, target.OrganizationID)
	if err != nil {
		return policy, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT COALESCE(group_id,''),COALESCE(machine_id,''),version,deny_control,watermark
		FROM organization_policy_versions
		WHERE organization_id=? AND version IN (
		  SELECT MAX(version) FROM organization_policy_versions
		  WHERE organization_id=? AND (group_id=? OR machine_id=? OR (group_id IS NULL AND machine_id IS NULL))
		  GROUP BY group_id,machine_id
		)
		ORDER BY machine_id IS NOT NULL, group_id IS NOT NULL`,
		target.OrganizationID, target.OrganizationID, target.GroupID, target.MachineID)
	if err != nil {
		return policy, err
	}
	defer rows.Close()
	for rows.Next() {
		var group, machine string
		var source wire.OrganizationPolicySource
		if err := rows.Scan(&group, &machine, &source.Version, &source.DenyControl, &source.RequireWatermark); err != nil {
			return policy, err
		}
		switch {
		case machine != "":
			source.Scope, source.TargetID = "device", machine
		case group != "":
			source.Scope, source.TargetID = "group", group
		default:
			source.Scope, source.TargetID = "organization", target.OrganizationID
		}
		policy.Sources = append(policy.Sources, source)
		policy.DenyControl = policy.DenyControl || source.DenyControl
		policy.RequireWatermark = policy.RequireWatermark || source.RequireWatermark
	}
	return policy, rows.Err()
}

func (s *Service) ReadPolicy(ctx context.Context, actor auth.Actor, req wire.OrganizationPolicyRead) (wire.OrganizationPolicyView, error) {
	var view wire.OrganizationPolicyView
	if !wire.ValidUUID(req.OrganizationID) || !wire.ValidUUID(req.MachineID) {
		return view, invalid()
	}
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := requirePolicyManager(ctx, tx, actor, req.OrganizationID); err != nil {
			return err
		}
		target, err := Machine(ctx, tx, req.OrganizationID, req.MachineID)
		if err != nil {
			return err
		}
		view.Effective, err = sessionPolicy(ctx, tx, target)
		if err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, "SELECT policy_revision FROM organizations WHERE id=?", req.OrganizationID).Scan(&view.Revision)
	})
	return view, err
}

func requirePolicyManager(ctx context.Context, tx *sql.Tx, actor auth.Actor, org string) error {
	if err := active(ctx, tx, actor); err != nil {
		return err
	}
	principal, err := Principal(ctx, tx, org, actor.AccountID)
	if err != nil {
		return err
	}
	if !principal.Role.Manages() {
		return denied()
	}
	return nil
}

func (s *Service) WritePolicy(ctx context.Context, actor auth.Actor, req wire.OrganizationPolicyWrite) (wire.OrganizationPolicyWritten, error) {
	var reply wire.OrganizationPolicyWritten
	if !wire.ValidUUID(req.OrganizationID) || !wire.ValidUUID(req.TargetID) ||
		req.IfRevision < 0 || req.RestoreVersion < 0 || (req.Profile == nil) == (req.RestoreVersion == 0) {
		return reply, invalid()
	}
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := requirePolicyManager(ctx, tx, actor, req.OrganizationID); err != nil {
			return err
		}
		var group, machine any
		switch req.Scope {
		case "organization":
			if req.TargetID != req.OrganizationID {
				return invalid()
			}
		case "group":
			var id string
			err := tx.QueryRowContext(ctx, "SELECT id FROM organization_groups WHERE organization_id=? AND id=?",
				req.OrganizationID, req.TargetID).Scan(&id)
			if err != nil {
				return found(err)
			}
			group = id
		case "device":
			if _, err := Machine(ctx, tx, req.OrganizationID, req.TargetID); err != nil {
				return err
			}
			machine = req.TargetID
		default:
			return invalid()
		}
		var profile wire.OrganizationPermissionProfile
		if req.Profile != nil {
			profile = *req.Profile
		} else if err := tx.QueryRowContext(ctx, `SELECT deny_control,watermark FROM organization_policy_versions
			WHERE organization_id=? AND version=? AND group_id IS ? AND machine_id IS ?`,
			req.OrganizationID, req.RestoreVersion, group, machine).
			Scan(&profile.DenyControl, &profile.RequireWatermark); err != nil {
			return found(err)
		}
		err := tx.QueryRowContext(ctx, `UPDATE organizations SET policy_revision=policy_revision+1
			WHERE id=? AND policy_revision=? RETURNING policy_revision`, req.OrganizationID, req.IfRevision).Scan(&reply.Revision)
		if errors.Is(err, sql.ErrNoRows) {
			return conflict("组织策略版本已变化，请刷新后重试")
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO organization_policy_versions
			(organization_id,version,group_id,machine_id,deny_control,watermark) VALUES(?,?,?,?,?,?)`,
			req.OrganizationID, reply.Revision, group, machine, profile.DenyControl, profile.RequireWatermark); err != nil {
			return err
		}
		return s.Audit.Write(ctx, tx, audit.Entry{ActorKind: "device", ActorID: actor.DeviceUUID,
			AccountID: actor.AccountID, IP: actor.IP, Action: "organization.policy.write", Target: req.TargetID,
			OrganizationID: req.OrganizationID, Outcome: "ok", OrganizationResource: req.TargetID,
			CorrelationID: req.OrganizationID + ":" + strconv.FormatInt(reply.Revision, 10),
			Detail: map[string]any{"organizationId": req.OrganizationID, "scope": req.Scope, "version": reply.Revision,
				"restoredVersion": req.RestoreVersion}})
	})
	return reply, err
}
