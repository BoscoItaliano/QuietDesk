package organizations

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

const dataRulesPrefix = "organization.data-rules:"
const desktopProofPrefix = "organization.desktop-proof:"

func dataRules(ctx context.Context, tx *sql.Tx, org string) (*wire.OrganizationDataRules, error) {
	var raw string
	err := tx.QueryRowContext(ctx, "SELECT value_json FROM settings WHERE key=?", dataRulesPrefix+org).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rules wire.OrganizationDataRules
	if err := json.Unmarshal([]byte(raw), &rules); err != nil {
		return nil, err
	}
	return &rules, nil
}

func (s *Service) SetDataRules(ctx context.Context, actor auth.Actor, org string, ifRevision int64, rules wire.OrganizationDataRules, allowPasskey bool, verify func(*sql.Tx) error) error {
	if rules.IdleLockSeconds != 0 && (rules.IdleLockSeconds < 15 || rules.IdleLockSeconds > 60) {
		return invalid()
	}
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := requirePolicyManager(ctx, tx, actor, org); err != nil {
			return err
		}
		var revision int64
		err := tx.QueryRowContext(ctx, `UPDATE organizations SET revision=revision+1,policy_revision=policy_revision+1,desktop_passkey_enabled=?
			WHERE id=? AND policy_revision=? RETURNING policy_revision`, allowPasskey && (rules.VerifyViewer || rules.IdleLockSeconds != 0), org, ifRevision).Scan(&revision)
		if errors.Is(err, sql.ErrNoRows) {
			return conflict("组织策略版本已变化，请刷新后重试")
		}
		if err != nil {
			return err
		}
		if err := verify(tx); err != nil {
			return err
		}
		if rules == (wire.OrganizationDataRules{}) {
			if _, err := tx.ExecContext(ctx, "DELETE FROM settings WHERE key=?", dataRulesPrefix+org); err != nil {
				return err
			}
		} else {
			var unsupported bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(
				SELECT 1 FROM organization_machines r JOIN managed_machines m ON m.id=r.machine_id
				WHERE r.organization_id=? AND NOT EXISTS(
					SELECT 1 FROM devices d WHERE d.uuid=m.device_uuid AND d.status='active'
					AND EXISTS(SELECT 1 FROM json_each(d.caps_json) WHERE value=?)
					AND EXISTS(SELECT 1 FROM json_each(d.caps_json) WHERE value=?)
					AND EXISTS(SELECT 1 FROM json_each(d.caps_json) WHERE value=?)
					AND EXISTS(SELECT 1 FROM json_each(d.caps_json) WHERE value=?)
					AND (NOT ? OR EXISTS(SELECT 1 FROM json_each(d.caps_json) WHERE value=?))))`,
				org, wire.ManagedHostAccessCapability, wire.OrganizationDataRulesCapability,
				wire.OrganizationHostCapability, wire.OrganizationPolicyCapability, rules.IdleLockSeconds != 0, wire.OrganizationIdleLockCapability).Scan(&unsupported); err != nil {
				return err
			}
			if unsupported {
				return policyUnsupported()
			}
			raw, err := json.Marshal(rules)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value_json) VALUES(?,?)
				ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json`, dataRulesPrefix+org, string(raw)); err != nil {
				return err
			}
			if err := rememberManagedHosts(ctx, tx, org); err != nil {
				return err
			}
		}
		return s.accessAudit(ctx, tx, actor, org, org, org, "data-rules", revision)
	})
}

type DesktopBinding struct {
	Organization, Machine, Account, Key string
	IdleGrant, IdleChallenge            string
	Revision, Version, Generation       int64
}

type desktopProof struct {
	DesktopBinding
	Session, Grant string
	Until          int64
	Passkey        string `json:",omitempty"`
}

// VerifyDesktop stores one short-lived verification for the selected signing
// installation. Grant issue consumes it in the transaction that creates the grant.
func (s *Service) VerifyDesktop(ctx context.Context, actor auth.Actor, org, machine string, session []byte, passkey bool, idleGrant, idleChallenge string, verify func(*sql.Tx, DesktopBinding) (string, error)) error {
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		binding, err := s.BindDesktopVerification(ctx, tx, actor, org, machine, passkey, idleGrant, idleChallenge)
		if err != nil {
			return err
		}
		credentialID, err := verify(tx, binding)
		if err != nil {
			return err
		}
		proof := desktopProof{DesktopBinding: binding, Passkey: credentialID,
			Session: hex.EncodeToString(session), Until: s.Clock.Now().Add(5 * time.Minute).Unix()}
		if idleGrant != "" {
			return s.saveIdleProof(ctx, tx, actor, proof)
		}
		if err := saveDesktopProof(ctx, tx, actor.DeviceUUID, proof); err != nil {
			return err
		}
		return s.accessAudit(ctx, tx, actor, org, actor.DeviceUUID, machine, "desktop-verified", binding.Revision)
	})
}

func (s *Service) BindDesktopVerification(ctx context.Context, tx *sql.Tx, actor auth.Actor, org, machine string, passkey bool, idleGrant, idleChallenge string) (DesktopBinding, error) {
	var binding DesktopBinding
	if !wire.ValidUUID(org) || !wire.ValidUUID(machine) || !wire.ValidDeviceUUID(actor.DeviceUUID) {
		return binding, invalid()
	}
	if err := active(ctx, tx, actor); err != nil {
		return binding, err
	}
	principal, err := Principal(ctx, tx, org, actor.AccountID)
	if err != nil {
		var failure auth.Failure
		if !errors.As(err, &failure) {
			return binding, err
		}
		principal, err = delegatedPrincipal(ctx, tx, org, actor.AccountID, s.Clock.Now().Unix())
	}
	if err != nil {
		return binding, err
	}
	target, err := Machine(ctx, tx, org, machine)
	if err != nil {
		return binding, err
	}
	if target.DeviceUUID == actor.DeviceUUID {
		return binding, denied()
	}
	if !principal.Role.Manages() {
		var assigned bool
		now := s.Clock.Now().Unix()
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM organization_delegations d
			JOIN devices v ON v.uuid=d.device_uuid AND v.sign_pub=d.device_key
			WHERE d.organization_id=? AND d.group_id=? AND d.account_id=? AND d.device_uuid=?
			AND d.revoked_at IS NULL AND d.starts_at<=? AND d.ends_at>?)`,
			org, target.GroupID, actor.AccountID, actor.DeviceUUID, now, now).Scan(&assigned); err != nil {
			return binding, err
		}
		if !assigned {
			return binding, denied()
		}
	}
	rules, err := dataRules(ctx, tx, org)
	if err != nil {
		return binding, err
	}
	if rules == nil || (idleGrant == "" && !rules.VerifyViewer) || (idleGrant != "" && rules.IdleLockSeconds == 0) {
		return binding, denied()
	}
	if passkey {
		var allowed bool
		if err := tx.QueryRowContext(ctx, "SELECT desktop_passkey_enabled FROM organizations WHERE id=?", org).Scan(&allowed); err != nil {
			return binding, err
		}
		if !allowed {
			return binding, denied()
		}
	}
	if idleGrant != "" || idleChallenge != "" {
		if err := s.bindIdleVerification(ctx, tx, target, actor, idleGrant, idleChallenge); err != nil {
			return binding, err
		}
	}
	binding = DesktopBinding{IdleGrant: idleGrant, IdleChallenge: idleChallenge, Organization: org, Machine: machine, Account: actor.AccountID,
		Revision: target.Revision, Version: target.MachineVersion}
	err = tx.QueryRowContext(ctx, `SELECT hex(d.sign_pub),a.auth_generation FROM devices d
			JOIN accounts a ON a.id=d.account_id WHERE d.uuid=?`, actor.DeviceUUID).Scan(&binding.Key, &binding.Generation)
	return binding, err
}

func saveDesktopProof(ctx context.Context, tx *sql.Tx, device string, proof desktopProof) error {
	raw, err := json.Marshal(proof)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO settings(key,value_json) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json`, desktopProofPrefix+device, string(raw))
	return err
}

func (s *Service) checkDesktopProof(ctx context.Context, tx *sql.Tx, actor auth.Actor, target Resource, grant string) (desktopProof, error) {
	var proof desktopProof
	var raw string
	err := tx.QueryRowContext(ctx, "SELECT value_json FROM settings WHERE key=?", desktopProofPrefix+actor.DeviceUUID).Scan(&raw)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &proof)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return proof, err
	}
	now := s.Clock.Now()
	if proof.Until <= now.Unix() || proof.Organization != target.OrganizationID || proof.Machine != target.MachineID ||
		proof.Account != actor.AccountID || proof.Revision != target.Revision || proof.Version != target.MachineVersion || proof.Grant != grant {
		return proof, desktopVerificationRequired()
	}
	return proof, liveDesktopProof(ctx, tx, actor, proof, now.Unix())
}

func liveDesktopProof(ctx context.Context, tx *sql.Tx, actor auth.Actor, proof desktopProof, now int64) error {
	var live bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM devices d JOIN accounts a ON a.id=d.account_id
		JOIN web_sessions w ON w.account_id=a.id WHERE d.uuid=? AND a.id=? AND a.auth_generation=?
		AND hex(d.sign_pub)=? AND lower(hex(w.id_hash))=? AND w.expires_at>?
		AND (?='' OR EXISTS(SELECT 1 FROM account_passkeys p WHERE p.id=? AND p.account_id=a.id)))`,
		actor.DeviceUUID, actor.AccountID, proof.Generation, proof.Key, proof.Session, now, proof.Passkey, proof.Passkey).Scan(&live)
	if err == nil && !live {
		err = desktopVerificationRequired()
	}
	return err
}

func desktopVerificationRequired() error {
	return auth.Reject(wire.CodeDenied, "请在组织控制台「委派与审批」为当前设备与桌面目标重新完成桌面验证")
}

func requireDataRulesViewer(ctx context.Context, tx *sql.Tx, device string, idleLock bool) error {
	var supported bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM json_each(caps_json) WHERE value=?)
		AND (NOT ? OR EXISTS(SELECT 1 FROM json_each(caps_json) WHERE value=?))
		FROM devices WHERE uuid=?`, wire.OrganizationDataRulesCapability, idleLock, wire.OrganizationIdleLockCapability, device).Scan(&supported)
	if err == nil && !supported {
		return viewerPolicyUnsupported()
	}
	return err
}

func viewerPolicyUnsupported() error {
	return auth.Reject(wire.CodeOrganizationPolicyUnsupported, "观看端版本不支持组织桌面策略")
}
