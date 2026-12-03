package organizations

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

const hostAccessPolicyPrefix = "organization.host-access:"
const hostAccessDevicePrefix = "managed.host-access:"

func hostAccessRequired(ctx context.Context, tx *sql.Tx, org string) (bool, error) {
	var required bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM settings WHERE key=? AND value_json='true')",
		hostAccessPolicyPrefix+org).Scan(&required)
	return required, err
}

// Remember the installation after removal of the machine binding so administrative
// revocation cannot silently turn the same installation into a personal host.
func rememberManagedHosts(ctx context.Context, tx *sql.Tx, org string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value_json)
		SELECT ? || m.device_uuid,json_quote(r.organization_id)
		FROM organization_machines r JOIN managed_machines m ON m.id=r.machine_id
		WHERE r.organization_id=? AND m.state='bound' AND EXISTS (
			SELECT 1 FROM settings WHERE (key=? AND value_json='true') OR key=?)
		ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json`,
		hostAccessDevicePrefix, org, hostAccessPolicyPrefix+org, dataRulesPrefix+org)
	return err
}

func (s *Service) SetHostAccess(ctx context.Context, actor auth.Actor, org string, required bool) error {
	if !wire.ValidUUID(org) {
		return invalid()
	}
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := requirePolicyManager(ctx, tx, actor, org); err != nil {
			return err
		}
		current, err := hostAccessRequired(ctx, tx, org)
		if err != nil || current == required {
			return err
		}
		if required {
			var unsupported bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(
				SELECT 1 FROM organization_machines r JOIN managed_machines m ON m.id=r.machine_id
				WHERE r.organization_id=? AND NOT EXISTS(
					SELECT 1 FROM devices d,json_each(d.caps_json) c WHERE d.uuid=m.device_uuid AND c.value=?)
				)`, org, wire.ManagedHostAccessCapability).Scan(&unsupported); err != nil {
				return err
			}
			if unsupported {
				return auth.Reject(wire.CodeOrganizationPolicyUnsupported, "存在无法执行强制条件访问的组织设备，请先更新客户端或从组织移除该设备")
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value_json) VALUES(?,?)
			ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json`,
			hostAccessPolicyPrefix+org, strconv.FormatBool(required)); err != nil {
			return err
		}
		if err := rememberManagedHosts(ctx, tx, org); err != nil {
			return err
		}
		var revision int64
		if err := tx.QueryRowContext(ctx, `UPDATE organizations SET revision=revision+1,policy_revision=policy_revision+1
			WHERE id=? RETURNING policy_revision`, org).Scan(&revision); err != nil {
			return err
		}
		return s.accessAudit(ctx, tx, actor, org, org, org, "host-policy", revision)
	})
}

func (s *Service) HostAccess(ctx context.Context, actor auth.Actor, _ wire.EmptyRequest) (wire.ManagedHostAccess, error) {
	var reply wire.ManagedHostAccess
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := auth.RequireActive(ctx, tx, actor); err != nil {
			return err
		}
		err := tx.QueryRowContext(ctx, `SELECT r.organization_id,o.policy_revision
			FROM managed_machines m JOIN organization_machines r ON r.machine_id=m.id
			JOIN organizations o ON o.id=r.organization_id
			WHERE m.device_uuid=? AND m.state='bound' AND r.custodian_id=?`,
			actor.DeviceUUID, actor.AccountID).Scan(&reply.OrganizationID, &reply.Revision)
		if errors.Is(err, sql.ErrNoRows) {
			return tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM settings WHERE key=?)",
				hostAccessDevicePrefix+actor.DeviceUUID).Scan(&reply.Detached)
		}
		if err != nil {
			return err
		}
		reply.Required, err = hostAccessRequired(ctx, tx, reply.OrganizationID)
		if err != nil || reply.Required {
			return err
		}
		rules, err := dataRules(ctx, tx, reply.OrganizationID)
		reply.Required = rules != nil
		return err
	})
	return reply, err
}

func rejectUnsupportedManagedHost(ctx context.Context, tx *sql.Tx, org, device string) error {
	required, err := hostAccessRequired(ctx, tx, org)
	if err != nil {
		return err
	}
	rules, err := dataRules(ctx, tx, org)
	if err != nil || !required && rules == nil {
		return err
	}
	var supported bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM json_each(caps_json) WHERE value=?)
		AND (NOT ? OR EXISTS(SELECT 1 FROM json_each(caps_json) WHERE value=?))
		AND (NOT ? OR EXISTS(SELECT 1 FROM json_each(caps_json) WHERE value=?))
		FROM devices WHERE uuid=?`, wire.ManagedHostAccessCapability, rules != nil, wire.OrganizationDataRulesCapability, rules != nil && rules.IdleLockSeconds != 0, wire.OrganizationIdleLockCapability, device).Scan(&supported); err != nil {
		return err
	}
	if !supported {
		return policyUnsupported()
	}
	return nil
}

func checkAssignedManagedHost(ctx context.Context, tx *sql.Tx, org, machine string) error {
	target, err := Machine(ctx, tx, org, machine)
	if err != nil {
		return err
	}
	return rejectUnsupportedManagedHost(ctx, tx, org, target.DeviceUUID)
}
