package devices

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"errors"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

const machineProposalLifetime = 5 * time.Minute
const machineOnlineLifetime = wire.MachineLeaseSeconds * time.Second

const machineStatusColumns = `id,version,state,COALESCE(device_uuid,''),expires_at,last_role,last_seen_at,online_until`

type machineRecord struct {
	wire.ManagedMachineStatus
	account       string
	key           []byte
	signInAddress string
}

func readMachine(ctx context.Context, db store.DBTX, id string) (machineRecord, error) {
	var m machineRecord
	var address sql.NullString
	err := db.QueryRowContext(ctx, `SELECT `+machineStatusColumns+`,account_id,sign_pub,
		(SELECT windows_sign_in FROM personal_windows_agents p WHERE p.id=managed_machines.id)
		FROM managed_machines WHERE id=?`, id).
		Scan(&m.ID, &m.Version, &m.State, &m.DeviceUUID, &m.ExpiresAt, &m.LastRole, &m.LastSeen, &m.OnlineUntil, &m.account, &m.key, &address)
	m.CanPublishWindowsSignIn = address.Valid
	m.signInAddress = address.String
	m.WindowsSignIn = wire.ValidWindowsSignInAddress(m.signInAddress)
	return m, err
}

func (m machineRecord) status(now int64) wire.ManagedMachineStatus {
	m.ManagedMachinePresence = m.ManagedMachinePresence.At(now)
	return m.ManagedMachineStatus
}

func machineConflict() error {
	return auth.Reject(wire.CodeDeviceConflict, "机器身份或关联冲突")
}

func machineRevoked() error {
	return auth.Reject(wire.CodeDeviceRevoked, "机器凭据已撤销")
}

func (s *Service) ManageMachine(ctx context.Context, actor auth.Actor, req wire.ManagedMachineOwnerRequest) (wire.ManagedMachineStatus, error) {
	var key ed25519.PublicKey
	if !wire.ValidDeviceUUID(req.ID) {
		return wire.ManagedMachineStatus{}, badRegistration()
	}
	switch req.Action {
	case wire.MachineReserve:
		var err error
		key, err = req.PublicKey()
		if err != nil || !wire.ValidDeviceUUID(req.DeviceUUID) || req.Version != 0 {
			return wire.ManagedMachineStatus{}, badRegistration()
		}
	case wire.MachineInspect:
		if req.Version != 0 || req.DeviceUUID != "" || req.SignPub != "" {
			return wire.ManagedMachineStatus{}, badRegistration()
		}
	case wire.MachineWindowsSignIn:
		if req.Version <= 0 || !wire.ValidDeviceUUID(req.DeviceUUID) || req.SignPub != "" || actor.DeviceUUID == req.DeviceUUID {
			return wire.ManagedMachineStatus{}, badRegistration()
		}
	case wire.MachineConfirm, wire.MachineUnlink, wire.MachineRevoke:
		if req.Version <= 0 || req.DeviceUUID != "" || req.SignPub != "" {
			return wire.ManagedMachineStatus{}, badRegistration()
		}
	default:
		return wire.ManagedMachineStatus{}, badRegistration()
	}
	var reply wire.ManagedMachineStatus
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := auth.RequireActive(ctx, tx, actor); err != nil {
			return err
		}
		now := s.Clock.Now().Unix()
		m, err := readMachine(ctx, tx, req.ID)
		if req.Action == wire.MachineReserve && errors.Is(err, sql.ErrNoRows) {
			m, err = s.reserveMachine(ctx, tx, actor, req, key, now)
			reply = m.status(now)
			return err
		}
		if errors.Is(err, sql.ErrNoRows) {
			return notFound()
		}
		if err != nil {
			return err
		}
		if m.account != actor.AccountID {
			return notFound()
		}
		before, target := m.State, m.DeviceUUID
		switch req.Action {
		case wire.MachineReserve:
			if req.DeviceUUID != m.DeviceUUID || !bytes.Equal(key, m.key) {
				return machineConflict()
			}
			if m.State != wire.MachineBound && m.ExpiresAt <= now {
				return auth.Reject(wire.CodeExpired, "机器登记已过期")
			}
		case wire.MachineConfirm:
			if err := confirmMachine(ctx, tx, &m, req.Version, now); err != nil {
				return err
			}
		case wire.MachineWindowsSignIn:
			if m.Version != req.Version || m.DeviceUUID != req.DeviceUUID || !m.status(now).WindowsSignIn {
				return auth.Reject(wire.CodeNotAllowed, "Windows 登录入口已不可用，请刷新设备状态")
			}
			m.WindowsSignInAddress = m.signInAddress
		case wire.MachineUnlink, wire.MachineRevoke:
			if err := retireMachine(ctx, tx, &m, req); err != nil {
				return err
			}
		}
		reply = m.status(now)
		if before == m.State {
			return nil
		}
		if before == wire.MachineBound || m.State == wire.MachineBound {
			if err := s.changed(ctx, tx, actor.AccountID); err != nil {
				return err
			}
		}
		return s.auditMachine(ctx, tx, actor, "machine."+string(req.Action), m, target)
	})
	return reply, err
}

func (s *Service) reserveMachine(ctx context.Context, tx *sql.Tx, actor auth.Actor, req wire.ManagedMachineOwnerRequest, key ed25519.PublicKey, now int64) (machineRecord, error) {
	var targetOwned bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM devices
		WHERE uuid=? AND account_id=? AND status='active')`, req.DeviceUUID, actor.AccountID).Scan(&targetOwned); err != nil {
		return machineRecord{}, err
	}
	if !targetOwned {
		return machineRecord{}, notFound()
	}
	if err := auth.CheckDeviceBan(ctx, tx, req.ID, key); err != nil {
		return machineRecord{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE managed_machines
		SET state='revoked',version=version+1,device_uuid=NULL,expires_at=0
		WHERE device_uuid=? AND state IN ('pending','proved') AND expires_at<=?`, req.DeviceUUID, now); err != nil {
		return machineRecord{}, err
	}
	m := machineRecord{ManagedMachineStatus: wire.ManagedMachineStatus{
		ManagedMachinePresence: wire.ManagedMachinePresence{ID: req.ID, Version: 1},
		State:                  wire.MachinePending, DeviceUUID: req.DeviceUUID, ExpiresAt: now + int64(machineProposalLifetime/time.Second),
	}}
	err := tx.QueryRowContext(ctx, `INSERT INTO managed_machines(id,account_id,sign_pub,state,device_uuid,expires_at)
		SELECT ?,?,?,?,?,? WHERE NOT EXISTS(SELECT 1 FROM devices WHERE sign_pub=? OR uuid=?)
		ON CONFLICT DO NOTHING RETURNING id`,
		m.ID, actor.AccountID, []byte(key), m.State, m.DeviceUUID, m.ExpiresAt, []byte(key), m.ID).Scan(&m.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return machineRecord{}, machineConflict()
	}
	if err != nil {
		return machineRecord{}, err
	}
	return m, s.auditMachine(ctx, tx, actor, "machine.reserve", m, m.DeviceUUID)
}

func confirmMachine(ctx context.Context, tx *sql.Tx, m *machineRecord, expected, now int64) error {
	if m.Version != expected {
		return machineConflict()
	}
	if m.State == wire.MachineBound {
		return nil
	}
	if m.State != wire.MachineProved {
		return machineConflict()
	}
	if m.ExpiresAt <= now {
		return auth.Reject(wire.CodeExpired, "机器登记已过期")
	}
	err := tx.QueryRowContext(ctx, `UPDATE managed_machines SET state='bound',expires_at=0
		WHERE id=? AND NOT EXISTS(SELECT 1 FROM managed_machines WHERE device_uuid=? AND state='bound')
		RETURNING state`, m.ID, m.DeviceUUID).Scan(&m.State)
	if errors.Is(err, sql.ErrNoRows) {
		return machineConflict()
	}
	if err == nil {
		m.ExpiresAt = 0
	}
	return err
}

func retireMachine(ctx context.Context, tx *sql.Tx, m *machineRecord, req wire.ManagedMachineOwnerRequest) error {
	next := wire.MachineRevoked
	if req.Action == wire.MachineUnlink {
		next = wire.MachineDetached
	}
	if m.State == next && (req.Version == m.Version || req.Version == m.Version-1) {
		return nil
	}
	if m.Version != req.Version || m.State == wire.MachineRevoked ||
		next == wire.MachineDetached && m.State != wire.MachineBound {
		return machineConflict()
	}
	_, err := tx.ExecContext(ctx, `UPDATE managed_machines SET state=?,version=version+1,device_uuid=NULL,
		expires_at=0,last_role='',last_seen_at=0,online_until=0 WHERE id=?`, next, m.ID)
	if err == nil {
		m.ManagedMachineStatus = wire.ManagedMachineStatus{
			State: next, ManagedMachinePresence: wire.ManagedMachinePresence{ID: m.ID, Version: m.Version + 1},
		}
	}
	return err
}

func (s *Service) auditMachine(ctx context.Context, tx *sql.Tx, actor auth.Actor, action string, m machineRecord, device string) error {
	return s.Audit.Write(ctx, tx, audit.Entry{ActorKind: "device", ActorID: actor.DeviceUUID, Action: action,
		Target: m.ID, AccountID: actor.AccountID, IP: actor.IP, Detail: map[string]any{"device": device, "version": m.Version}})
}

func (s *Service) MachineKey(ctx context.Context, id string) (ed25519.PublicKey, error) {
	var key []byte
	err := s.DB.QueryRowContext(ctx, `SELECT sign_pub FROM managed_machines WHERE id=?`, id).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, auth.Reject(wire.CodeBadSignature, "请求签名无效")
	}
	return key, err
}

func activeMachine(ctx context.Context, tx *sql.Tx, id string, key ed25519.PublicKey, version int64) (machineRecord, error) {
	m, err := readMachine(ctx, tx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return m, machineRevoked()
	}
	if err != nil {
		return m, err
	}
	if !bytes.Equal(m.key, key) || m.Version != version || m.State == wire.MachineRevoked || m.State == wire.MachineDetached {
		return m, machineRevoked()
	}
	return m, auth.RequireActive(ctx, tx, auth.Actor{AccountID: m.account, DeviceUUID: m.DeviceUUID})
}

func (s *Service) ReportMachine(ctx context.Context, id string, key ed25519.PublicKey, req wire.ManagedMachineRuntimeRequest) (wire.ManagedMachineStatus, error) {
	if req.Version <= 0 || req.Role != "" && req.Role != wire.MachineOffline && !req.Role.Live() ||
		req.WindowsSignInAddress != "" && (req.Role != wire.MachineAgent || !wire.ValidWindowsSignInAddress(req.WindowsSignInAddress)) ||
		req.WakeProof != "" && (!req.Role.Live() || !wire.ValidDeviceUUID(req.WakeProof)) {
		return wire.ManagedMachineStatus{}, badRegistration()
	}
	var reply wire.ManagedMachineStatus
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		m, err := activeMachine(ctx, tx, id, key, req.Version)
		if err != nil {
			return err
		}
		now := s.Clock.Now().Unix()
		previousUntil, previousRole := m.OnlineUntil, m.LastRole
		previousAddress := m.signInAddress
		switch {
		case m.State != wire.MachineBound:
			if m.ExpiresAt <= now {
				return auth.Reject(wire.CodeExpired, "机器登记已过期")
			}
			if req.Role != "" {
				return auth.Reject(wire.CodeNotAllowed, "机器尚未确认关联")
			}
			if m.State == wire.MachinePending {
				if _, err := tx.ExecContext(ctx, `UPDATE managed_machines SET state='proved' WHERE id=?`, id); err != nil {
					return err
				}
				m.State = wire.MachineProved
			}
		case req.Role.Live():
			m.LastRole, m.LastSeen, m.OnlineUntil = req.Role, now, now+int64(machineOnlineLifetime/time.Second)
		case req.Role == wire.MachineOffline:
			m.OnlineUntil = 0
		}
		if req.Role != "" {
			m.signInAddress = ""
			if m.CanPublishWindowsSignIn && req.Role == wire.MachineAgent {
				m.signInAddress = req.WindowsSignInAddress
			}
			m.WindowsSignIn = m.signInAddress != ""
		}
		reply = m.status(now)
		if req.Role.Live() && previousUntil > 0 && previousUntil <= now {
			if _, err := tx.ExecContext(ctx, `UPDATE organization_machine_health SET epoch=? WHERE machine_id=?`, rand.Text(), id); err != nil {
				return err
			}
		}
		if req.Role == wire.MachineAgent && req.HealthCapable {
			reply.HealthGrant, err = s.machineHealth(ctx, tx, m, req, now, previousUntil)
			if err != nil {
				return err
			}
		}
		if req.Role.Live() {
			reply.WakeChallenge, err = wakeHeartbeat(ctx, tx, m, req.WakeProof, now)
			if err != nil {
				return err
			}
		}
		if req.Role == "" {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `UPDATE managed_machines SET last_role=?,last_seen_at=?,online_until=?,windows_sign_in=? WHERE id=?`,
			m.LastRole, m.LastSeen, m.OnlineUntil, m.signInAddress, id); err != nil {
			return err
		}
		if (previousUntil > 0) != (m.OnlineUntil > 0) {
			if err := s.recordManagedPresence(ctx, tx, id, m.account, m.OnlineUntil > 0, now); err != nil {
				return err
			}
		}
		if previousUntil != m.OnlineUntil || previousRole != m.LastRole || previousAddress != m.signInAddress {
			return s.changed(ctx, tx, m.account)
		}
		return nil
	})
	// The machine needs its state and lease. The account-side device ID is omitted.
	reply.DeviceUUID = ""
	return reply, err
}

func (s *Service) SweepManagedMachines(ctx context.Context) error {
	now := s.Clock.Now().Unix()
	var expired bool
	if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM managed_machines
		WHERE online_until>0 AND online_until<=?)`, now).Scan(&expired); err != nil || !expired {
		return err
	}
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `UPDATE managed_machines SET online_until=0
			WHERE online_until>0 AND online_until<=? RETURNING id,account_id`, now)
		if err != nil {
			return err
		}
		defer rows.Close()
		accounts := make(map[string]bool)
		var expired []struct{ id, account string }
		for rows.Next() {
			var machine struct{ id, account string }
			if err := rows.Scan(&machine.id, &machine.account); err != nil {
				return err
			}
			accounts[machine.account] = true
			expired = append(expired, machine)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, m := range expired {
			if err := s.recordManagedPresence(ctx, tx, m.id, m.account, false, now); err != nil {
				return err
			}
		}
		for account := range accounts {
			if err := s.changed(ctx, tx, account); err != nil {
				return err
			}
		}
		return nil
	})
}
