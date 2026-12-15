package devices

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
)

// A Windows worker normally checks in every 25 seconds. No listener, inbound
// firewall rule, credential or client-controlled command is sent to the PC.
const bootCheckSeconds = 45

func checkBoot(ctx context.Context, tx *sql.Tx, actor auth.Actor, m machineRecord, req wire.ManagedMachineOwnerRequest, now int64) (*wire.WindowsBootCheck, error) {
	if m.State != wire.MachineBound || m.Version != req.Version || m.DeviceUUID != req.DeviceUUID ||
		m.DeviceUUID == actor.DeviceUUID || m.LastRole != wire.MachineAgent || m.OnlineUntil <= now {
		return nil, machineConflict()
	}
	var windows bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM devices
		WHERE account_id=? AND uuid=? AND platform='windows' AND status='active')`,
		actor.AccountID, m.DeviceUUID).Scan(&windows); err != nil {
		return nil, err
	}
	if !windows {
		return nil, notFound()
	}
	if req.Action == wire.MachineCheckBoot {
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return nil, err
		}
		// Retries keep their original expiry. A concurrent request cannot displace
		// an outstanding check or inspect a reply for another viewer.
		if _, err := tx.ExecContext(ctx, `INSERT INTO windows_boot_checks
			(machine_id,version,requester,check_id,challenge,expires_at) VALUES (?,?,?,?,?,?)
			ON CONFLICT(machine_id) DO UPDATE SET version=excluded.version, requester=excluded.requester,
			check_id=excluded.check_id, challenge=excluded.challenge, expires_at=excluded.expires_at, responded_at=0
			WHERE windows_boot_checks.expires_at<=? OR windows_boot_checks.version<>excluded.version`,
			m.ID, req.Version, actor.DeviceUUID, req.CheckID, hex.EncodeToString(nonce[:]), now+bootCheckSeconds, now); err != nil {
			return nil, err
		}
	}
	var check wire.WindowsBootCheck
	err := tx.QueryRowContext(ctx, `SELECT check_id, expires_at, responded_at FROM windows_boot_checks
		WHERE machine_id=? AND version=? AND requester=? AND check_id=? AND expires_at>?`,
		m.ID, req.Version, actor.DeviceUUID, req.CheckID, now).Scan(&check.ID, &check.ExpiresAt, &check.RespondedAt)
	if errors.Is(err, sql.ErrNoRows) {
		if req.Action == wire.MachineCheckBoot {
			return nil, auth.Reject(wire.CodeDeviceConflict, "开机服务检查正在进行，请稍后再试")
		}
		return nil, auth.Reject(wire.CodeExpired, "本次开机服务检查已结束")
	}
	return &check, err
}

// Called only after verifying the machine signature and the current binding.
// A late, stale or duplicate answer cannot invalidate a legitimate heartbeat.
func bootChallenge(ctx context.Context, tx *sql.Tx, m machineRecord, proof string, now int64) (string, error) {
	if proof != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE windows_boot_checks SET responded_at=?,challenge=''
			WHERE machine_id=? AND version=? AND expires_at>? AND responded_at=0 AND challenge=?`,
			now, m.ID, m.Version, now, proof); err != nil {
			return "", err
		}
	}
	var challenge string
	err := tx.QueryRowContext(ctx, `SELECT challenge FROM windows_boot_checks
		WHERE machine_id=? AND version=? AND expires_at>? AND responded_at=0`, m.ID, m.Version, now).Scan(&challenge)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return challenge, err
}
