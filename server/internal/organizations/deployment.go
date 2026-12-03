package organizations

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

var installVersion = regexp.MustCompile(`^[0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6}(\.[0-9]{1,10})?$`)

func issueDeploymentInvite(ctx context.Context, tx *sql.Tx, req wire.OrganizationWriteRequest, digest []byte, now int64) (string, error) {
	if _, err := Principal(ctx, tx, req.OrganizationID, req.TargetID); err != nil {
		return "", err
	}
	id, err := auth.NewUUID()
	if err != nil {
		return "", err
	}
	var saved string
	err = tx.QueryRowContext(ctx, `INSERT INTO organization_deployment_invites
		(id,organization_id,group_id,custodian_id,token_hash,expires_at,remaining)
		SELECT ?,?,?,?,?,?,? WHERE EXISTS(SELECT 1 FROM organization_groups WHERE organization_id=? AND id=?)
		ON CONFLICT(token_hash) DO NOTHING RETURNING id`, id, req.OrganizationID, req.GroupID, req.TargetID,
		digest, now+req.LifetimeMinutes*60, req.MaxUses, req.OrganizationID, req.GroupID).Scan(&saved)
	return saved, found(err)
}

func (s *Service) EnrollMachine(ctx context.Context, machine string, key ed25519.PublicKey, req wire.MachineEnrollmentRequest) (wire.MachineEnrollmentReceipt, error) {
	var receipt wire.MachineEnrollmentReceipt
	digest, err := auth.TokenDigest(req.Code)
	if err != nil || !wire.ValidUUID(req.InviteID) || !wire.ValidUUID(req.OrganizationID) ||
		!wire.ValidUUID(req.GroupID) || machine != req.MachineID || req.MachineVersion <= 0 ||
		!installVersion.MatchString(req.InstallVersion) {
		return receipt, invalid()
	}
	err = store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		var account, device string
		err := tx.QueryRowContext(ctx, `SELECT account_id,device_uuid FROM managed_machines
			WHERE id=? AND sign_pub=? AND version=? AND state='bound'`,
			machine, []byte(key), req.MachineVersion).Scan(&account, &device)
		if errors.Is(err, sql.ErrNoRows) {
			return auth.Reject(wire.CodeDeviceRevoked, "机器身份尚未绑定或已撤销")
		}
		if err != nil {
			return err
		}
		if err := auth.RequireActive(ctx, tx, auth.Actor{AccountID: account, DeviceUUID: device}); err != nil {
			return err
		}

		var expires, remaining int64
		var revoked bool
		err = tx.QueryRowContext(ctx, `SELECT expires_at,remaining,revoked_at IS NOT NULL
			FROM organization_deployment_invites WHERE id=? AND organization_id=? AND group_id=?
			AND custodian_id=? AND token_hash=?`, req.InviteID, req.OrganizationID, req.GroupID, account, digest).
			Scan(&expires, &remaining, &revoked)
		badInvite := auth.Reject(wire.CodeTokenInvalid, "设备入组邀请无效、已用完或已撤销")
		if errors.Is(err, sql.ErrNoRows) {
			return badInvite
		}
		if err != nil {
			return err
		}

		var stored []byte
		err = tx.QueryRowContext(ctx, `SELECT receipt_json FROM organization_deployment_receipts
			WHERE invite_id=? AND machine_id=?`, req.InviteID, machine).Scan(&stored)
		if err == nil {
			target, err := Machine(ctx, tx, req.OrganizationID, machine)
			if err != nil {
				return err
			}
			if target.GroupID != req.GroupID {
				return conflict("设备已移动到其他组")
			}
			return json.Unmarshal(stored, &receipt)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		now := s.Clock.Now().Unix()
		if revoked || remaining == 0 {
			return badInvite
		}
		if expires <= now {
			return auth.Reject(wire.CodeExpired, "设备入组邀请已过期")
		}

		var assigned string
		err = tx.QueryRowContext(ctx, `INSERT INTO organization_machines(machine_id,organization_id,custodian_id,group_id)
			VALUES(?,?,?,?) ON CONFLICT(machine_id) DO NOTHING RETURNING machine_id`,
			machine, req.OrganizationID, account, req.GroupID).Scan(&assigned)
		if errors.Is(err, sql.ErrNoRows) {
			return conflict("此机器已归属组织")
		}
		if err != nil {
			return err
		}
		if err := checkAssignedManagedHost(ctx, tx, req.OrganizationID, assigned); err != nil {
			return err
		}
		if err := rememberManagedHosts(ctx, tx, req.OrganizationID); err != nil {
			return err
		}
		policy, err := sessionPolicy(ctx, tx, Resource{OrganizationID: req.OrganizationID, GroupID: req.GroupID, MachineID: machine})
		if err != nil {
			return err
		}
		receipt = wire.MachineEnrollmentReceipt{InviteID: req.InviteID, OrganizationID: req.OrganizationID,
			GroupID: req.GroupID, MachineID: machine, MachineVersion: req.MachineVersion,
			InstallVersion: req.InstallVersion, EnrolledAt: now, Policy: policy}
		data, err := json.Marshal(receipt)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO organization_deployment_receipts VALUES(?,?,?)`, req.InviteID, machine, string(data)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE organization_deployment_invites SET remaining=remaining-1 WHERE id=?`, req.InviteID); err != nil {
			return err
		}
		return s.Audit.Write(ctx, tx, audit.Entry{ActorKind: "machine", ActorID: machine, AccountID: account,
			Action: "organization.enroll-machine", Target: req.OrganizationID, OrganizationID: req.OrganizationID,
			OrganizationResource: machine, Outcome: "ok", CorrelationID: req.InviteID,
			Detail: map[string]any{"groupId": req.GroupID, "installVersion": req.InstallVersion, "policy": policy}})
	})
	return receipt, err
}
