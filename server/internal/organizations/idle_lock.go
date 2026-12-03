package organizations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
)

const idleLockPrefix = "organization.idle-lock:"

type idleLock struct {
	Challenge string
	Expires   int64
	Proof     *desktopProof
	Consumed  bool
}

func loadIdleLock(ctx context.Context, tx *sql.Tx, grant string) (idleLock, error) {
	var lock idleLock
	var raw string
	err := tx.QueryRowContext(ctx, "SELECT value_json FROM settings WHERE key=?", idleLockPrefix+grant).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return lock, nil
	}
	if err != nil {
		return lock, err
	}
	err = json.Unmarshal([]byte(raw), &lock)
	return lock, err
}

func saveIdleLock(ctx context.Context, tx *sql.Tx, grant string, lock idleLock) error {
	raw, err := json.Marshal(lock)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO settings(key,value_json) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json`, idleLockPrefix+grant, string(raw))
	return err
}

// The host first registers a challenge by checking its current claimed grant.
// A fresh check of that grant consumes a matching browser proof at most once.
func (s *Service) checkIdleLock(ctx context.Context, tx *sql.Tx, grant, challenge string, expires int64, viewer auth.Actor) (bool, error) {
	lock, err := loadIdleLock(ctx, tx, grant)
	if err != nil {
		return false, err
	}
	if lock.Challenge != challenge {
		if lock.Challenge != "" && !lock.Consumed {
			return false, grantDenied()
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE key GLOB ? AND json_extract(value_json,'$.Expires')<=?`,
			idleLockPrefix+"*", s.Clock.Now().Unix()); err != nil {
			return false, err
		}
		return false, saveIdleLock(ctx, tx, grant, idleLock{Challenge: challenge, Expires: expires})
	}
	if lock.Proof == nil || lock.Consumed {
		return false, nil
	}
	if err := liveDesktopProof(ctx, tx, viewer, *lock.Proof, s.Clock.Now().Unix()); err != nil {
		var denied auth.Failure
		if !errors.As(err, &denied) {
			return false, err
		}
		lock.Proof = nil
		return false, saveIdleLock(ctx, tx, grant, lock)
	}
	proof := lock.Proof
	lock.Proof = nil
	lock.Consumed = true
	if err := saveIdleLock(ctx, tx, grant, lock); err != nil {
		return false, err
	}
	return true, s.grantAudit(ctx, tx, viewer, "idle-resumed", grant, proof.Organization, proof.Machine, "")
}

func (s *Service) bindIdleVerification(ctx context.Context, tx *sql.Tx, target Resource, viewer auth.Actor, grant, challenge string) error {
	if !wire.ValidUUID(grant) || !wire.ValidUUID(challenge) {
		return invalid()
	}
	lock, err := loadIdleLock(ctx, tx, grant)
	if err != nil {
		return err
	}
	if lock.Challenge != challenge || lock.Consumed || lock.Proof != nil {
		return auth.Reject(wire.CodeDenied, "此锁定挑战当前无法使用，请返回 QuietDesk 查看会话状态")
	}
	var live bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM organization_grants g
		WHERE g.id=? AND g.organization_id=? AND g.machine_id=? AND g.audience=?
		AND g.subject_account=? AND g.subject_device=? AND g.revision=? AND g.machine_version=?
		AND g.action=? AND g.claimed_at IS NOT NULL AND g.revoked_at IS NULL AND g.expires_at>?
		AND NOT EXISTS(SELECT 1 FROM audit WHERE action='organization.session.ended' AND correlation_id=g.id))`,
		grant, target.OrganizationID, target.MachineID, target.DeviceUUID, viewer.AccountID, viewer.DeviceUUID,
		target.Revision, target.MachineVersion, wire.OrganizationDesktopAction, s.Clock.Now().Unix()).Scan(&live)
	if err == nil && !live {
		err = grantDenied()
	}
	return err
}

func (s *Service) saveIdleProof(ctx context.Context, tx *sql.Tx, actor auth.Actor, proof desktopProof) error {
	raw, err := json.Marshal(proof)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE settings SET value_json=json_set(value_json,'$.Proof',json(?)) WHERE key=?`,
		string(raw), idleLockPrefix+proof.IdleGrant); err != nil {
		return err
	}
	return s.accessAudit(ctx, tx, actor, proof.Organization, actor.DeviceUUID, proof.Machine, "desktop-idle-verified", proof.Revision)
}
