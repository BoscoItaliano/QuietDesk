package devices

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

const wakeLifetime = 2 * time.Minute

const wakeColumns = `id,requested_by,target,target_version,proxy,proxy_version,site,created,expires,state,reason,claimed,sent,online,test_device,test_provider,test_forwarded,test_power`

func scanWake(row *sql.Row) (*wire.WakeJob, error) {
	var j wire.WakeJob
	var receipt wire.WakeTestReceipt
	err := row.Scan(&j.ID, &j.RequestedBy, &j.Target, &j.TargetVersion, &j.Proxy, &j.ProxyVersion, &j.Site,
		&j.CreatedAt, &j.ExpiresAt, &j.State, &j.Reason, &j.ClaimedAt, &j.SentAt, &j.OnlineAt, &j.TestDevice, &receipt.Provider, &receipt.Forwarded, &receipt.Power)
	if err != nil {
		return nil, err
	}
	if receipt.Provider != "" {
		j.TestReceipt = &receipt
	}
	return &j, nil
}

func (s *Service) WakeOwner(ctx context.Context, actor auth.Actor, req wire.WakeOwnerRequest) (wire.WakeOwnerReply, error) {
	var reply wire.WakeOwnerReply
	if err := validateWakeOwner(&req); err != nil {
		return reply, err
	}
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := auth.RequireActive(ctx, tx, actor); err != nil {
			return err
		}
		now := s.Clock.Now()
		switch req.Action {
		case wire.WakeList:
			var err error
			reply.Members, err = listWakeMembers(ctx, tx, actor.AccountID)
			return err
		case wire.WakeInspect, wire.WakeCancel:
			if err := expireWake(ctx, tx, now.Unix()); err != nil {
				return err
			}
			if req.Action == wire.WakeCancel {
				_, err := tx.ExecContext(ctx, `UPDATE wake_jobs SET state='revoked',reason='canceled'
					WHERE id=? AND account=? AND state IN ('pending','claimed','sent')`, req.ID, actor.AccountID)
				if err != nil {
					return err
				}
			}
			var err error
			reply.Job, err = scanWake(tx.QueryRowContext(ctx, `SELECT `+wakeColumns+` FROM wake_jobs WHERE id=? AND account=?`,
				req.ID, actor.AccountID))
			if errors.Is(err, sql.ErrNoRows) {
				return notFound()
			}
			return err
		default:
			var owned bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM managed_machines
				WHERE id=? AND account_id=? AND state='bound')`, req.Machine, actor.AccountID).Scan(&owned); err != nil {
				return err
			}
			if !owned {
				return notFound()
			}
		}
		switch req.Action {
		case wire.WakeConfigureSite:
			if _, err := tx.ExecContext(ctx, `DELETE FROM wake_members WHERE machine=? AND site<>?`, req.Machine, req.Site); err != nil {
				return err
			}
			if req.Site == "" {
				return nil
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO wake_members(machine,account,site) VALUES(?,?,?) ON CONFLICT DO NOTHING`,
				req.Machine, actor.AccountID, req.Site)
			return err
		case wire.WakeRegister:
			var matches bool
			err := tx.QueryRowContext(ctx, `SELECT count(*)=2 FROM wake_members WHERE account=? AND site=? AND machine IN (?,?)`,
				actor.AccountID, req.Site, req.Machine, req.Proxy).Scan(&matches)
			if err != nil {
				return err
			}
			if !matches {
				reply.Reason = wire.WakeSiteMismatch
				return nil
			}
			if req.TestDevice != "" {
				var reused bool
				if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM wake_targets WHERE proxy=? AND test_device=? AND target<>?)`,
					req.Proxy, req.TestDevice, req.Machine).Scan(&reused); err != nil {
					return err
				}
				if reused {
					return machineConflict()
				}
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM wake_targets WHERE target=? AND (proxy<>? OR mac<>? OR test_device<>?)`,
				req.Machine, req.Proxy, req.MAC, req.TestDevice); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO wake_targets(target,proxy,mac,test_device) VALUES(?,?,?,?) ON CONFLICT DO NOTHING`,
				req.Machine, req.Proxy, req.MAC, req.TestDevice)
			return err
		case wire.WakeUnregister:
			_, err := tx.ExecContext(ctx, `DELETE FROM wake_targets WHERE target=?`, req.Machine)
			return err
		case wire.WakeCreate:
			if err := expireWake(ctx, tx, now.Unix()); err != nil {
				return err
			}
			return createWake(ctx, tx, actor, req, now, &reply)
		}
		return nil
	})
	return reply, err
}

func validateWakeOwner(req *wire.WakeOwnerRequest) error {
	expected := wire.WakeOwnerRequest{Action: req.Action}
	switch req.Action {
	case wire.WakeList:
	case wire.WakeInspect, wire.WakeCancel:
		if !wire.ValidDeviceUUID(req.ID) {
			return badRegistration()
		}
		expected.ID = req.ID
	case wire.WakeConfigureSite, wire.WakeRegister, wire.WakeUnregister, wire.WakeCreate:
		if !wire.ValidDeviceUUID(req.Machine) {
			return badRegistration()
		}
		expected.Machine = req.Machine
		switch req.Action {
		case wire.WakeConfigureSite:
			if req.Site != "" && !wire.ValidDeviceUUID(req.Site) {
				return badRegistration()
			}
			expected.Site = req.Site
		case wire.WakeRegister:
			mac, err := wire.ParseWakeMAC(req.MAC)
			if err != nil || !wire.ValidDeviceUUID(req.Site) || !wire.ValidDeviceUUID(req.Proxy) || req.Proxy == req.Machine {
				return badRegistration()
			}
			req.MAC = mac.String()
			expected.Site, expected.Proxy, expected.MAC = req.Site, req.Proxy, req.MAC
		case wire.WakeCreate:
			if !wire.ValidDeviceUUID(req.Key) {
				return badRegistration()
			}
			expected.Key = req.Key
		}
	default:
		return badRegistration()
	}
	if req.Action == wire.WakeRegister || req.Action == wire.WakeCreate {
		if req.TestDevice != "" && !wire.ValidDeviceUUID(req.TestDevice) {
			return badRegistration()
		}
		expected.TestDevice = req.TestDevice
	}
	if *req != expected {
		return badRegistration()
	}
	return nil
}

func listWakeMembers(ctx context.Context, db store.DBTX, account string) ([]wire.WakeMember, error) {
	rows, err := db.QueryContext(ctx, `SELECT m.machine,m.site,COALESCE(t.proxy,''),COALESCE(t.mac,''),COALESCE(t.test_device,'')
		FROM wake_members m LEFT JOIN wake_targets t ON t.target=m.machine
		WHERE m.account=? ORDER BY m.machine`, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var members []wire.WakeMember
	for rows.Next() {
		var m wire.WakeMember
		if err := rows.Scan(&m.Machine, &m.Site, &m.Proxy, &m.MAC, &m.TestDevice); err != nil {
			return nil, err
		}
		members = append(members, m)
	}
	return members, rows.Err()
}

func (s *Service) SweepWake(ctx context.Context) error {
	return expireWake(ctx, s.DB, s.Clock.Now().Unix())
}

func expireWake(ctx context.Context, db store.DBTX, now int64) error {
	_, err := db.ExecContext(ctx, `UPDATE wake_jobs SET state='timed_out',
		reason=CASE WHEN state='claimed' AND (test_provider='' OR test_provider='unknown') THEN 'dispatch_unknown' ELSE 'expired' END
		WHERE expires<=? AND state IN ('pending','claimed','sent')`, now)
	return err
}

func createWake(ctx context.Context, tx *sql.Tx, actor auth.Actor, req wire.WakeOwnerRequest, now time.Time, reply *wire.WakeOwnerReply) error {
	account := actor.AccountID
	j, err := scanWake(tx.QueryRowContext(ctx, `SELECT `+wakeColumns+` FROM wake_jobs WHERE id=(
		SELECT job FROM wake_keys WHERE account=? AND key=?)`, account, req.Key))
	switch {
	case err == nil:
		if j.Target != req.Machine || j.TestDevice != req.TestDevice {
			return machineConflict()
		}
		reply.Job = j
		return nil
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM wake_keys WHERE account=? AND created>?`,
		account, now.Unix()-60).Scan(&count); err != nil {
		return err
	}
	if count >= 12 {
		return auth.Limited(60)
	}
	j, err = scanWake(tx.QueryRowContext(ctx, `SELECT `+wakeColumns+` FROM wake_jobs
		WHERE target=? AND state IN ('pending','claimed','sent')`, req.Machine))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		j, reply.Reason, err = insertWake(ctx, tx, actor, req, now)
		if err != nil || j == nil {
			return err
		}
	case err != nil:
		return err
	case j.TestDevice != req.TestDevice:
		reply.Reason = wire.WakeTestConfirmation
		return nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO wake_keys(account,key,job,created) VALUES(?,?,?,?)`,
		account, req.Key, j.ID, now.Unix()); err != nil {
		return err
	}
	reply.Job = j
	return nil
}

func insertWake(ctx context.Context, tx *sql.Tx, actor auth.Actor, req wire.WakeOwnerRequest, now time.Time) (*wire.WakeJob, wire.WakeReason, error) {
	target := req.Machine
	var j wire.WakeJob
	err := tx.QueryRowContext(ctx, `SELECT target.version,COALESCE(t.proxy,''),COALESCE(proxy.version,0),COALESCE(m.site,''),COALESCE(t.test_device,'')
		FROM managed_machines target LEFT JOIN wake_members m ON m.machine=target.id
		LEFT JOIN wake_targets t ON t.target=m.machine LEFT JOIN managed_machines proxy ON proxy.id=t.proxy
		WHERE target.id=?`, target).Scan(&j.TargetVersion, &j.Proxy, &j.ProxyVersion, &j.Site, &j.TestDevice)
	if err != nil {
		return nil, "", err
	}
	if j.Site == "" {
		return nil, wire.WakeNotRegistered, nil
	}
	if j.Proxy == "" {
		return nil, wire.WakeNoProxy, nil
	}
	if j.TestDevice != req.TestDevice {
		return nil, wire.WakeTestConfirmation, nil
	}
	var recent bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM wake_jobs WHERE target=? AND created>?)`,
		target, now.Unix()-10).Scan(&recent); err != nil {
		return nil, "", err
	}
	if recent {
		return nil, "", auth.Limited(10)
	}
	j.ID, err = auth.NewUUID()
	if err != nil {
		return nil, "", err
	}
	j.RequestedBy = actor.DeviceUUID
	j.Target, j.CreatedAt, j.ExpiresAt, j.State = target, now.Unix(), now.Add(wakeLifetime).Unix(), wire.WakePending
	_, err = tx.ExecContext(ctx, `INSERT INTO wake_jobs(id,account,requested_by,target,target_version,proxy,proxy_version,site,created,expires,test_device)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`, j.ID, actor.AccountID, j.RequestedBy, target, j.TargetVersion, j.Proxy, j.ProxyVersion, j.Site, j.CreatedAt, j.ExpiresAt, j.TestDevice)
	return &j, "", err
}

func (s *Service) WakeRuntime(ctx context.Context, id string, key ed25519.PublicKey, req wire.WakeRuntimeRequest) (wire.WakeRuntimeReply, error) {
	var reply wire.WakeRuntimeReply
	if !validWakeRuntime(req) {
		return reply, badRegistration()
	}
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		m, err := activeMachine(ctx, tx, id, key, req.Version)
		if err != nil {
			return err
		}
		if m.State != wire.MachineBound {
			return auth.Reject(wire.CodeNotAllowed, "机器尚未确认关联")
		}
		now := s.Clock.Now()
		if err := expireWake(ctx, tx, now.Unix()); err != nil {
			return err
		}
		if req.ID != "" {
			reply.Job, err = finishWake(ctx, tx, m, req, now)
			return err
		}
		return claimWake(ctx, tx, m, req, now, &reply)
	})
	return reply, err
}

func validWakeRuntime(req wire.WakeRuntimeRequest) bool {
	if req.Version <= 0 || !wire.ValidDeviceUUID(req.Site) ||
		(req.TestDevice != "" && !wire.ValidDeviceUUID(req.TestDevice)) {
		return false
	}
	if req.ID == "" {
		return req.Reason == "" && req.TestReceipt == nil
	}
	if !wire.ValidDeviceUUID(req.ID) {
		return false
	}
	if req.TestDevice == "" {
		return req.TestReceipt == nil && req.Reason.LocalResult()
	}
	return req.Reason == "" && req.TestReceipt != nil && req.TestReceipt.Valid()
}

func claimWake(ctx context.Context, tx *sql.Tx, m machineRecord, req wire.WakeRuntimeRequest, now time.Time, reply *wire.WakeRuntimeReply) error {
	j, err := scanWake(tx.QueryRowContext(ctx, `SELECT `+wakeColumns+` FROM wake_jobs
		WHERE proxy=? AND proxy_version=? AND state='pending' AND test_device=? AND (test_device='' OR site=?)
        ORDER BY created,id LIMIT 1`, m.ID, m.Version, req.TestDevice, req.Site))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	reply.Job = j
	if j.Site != req.Site {
		j.State, j.Reason = wire.WakeFailed, wire.WakeSiteMismatch
		_, err := tx.ExecContext(ctx, `UPDATE wake_jobs SET state='failed',reason='site_mismatch' WHERE id=?`, j.ID)
		return err
	}
	if err := tx.QueryRowContext(ctx, `SELECT mac FROM wake_targets WHERE target=?`, j.Target).Scan(&reply.MAC); err != nil {
		return err
	}
	until := min(now.UnixMilli()+wire.WakeGrantMillis, j.ExpiresAt*1000)
	reply.BudgetMillis = until - now.UnixMilli()
	j.State, j.ClaimedAt = wire.WakeClaimed, now.Unix()
	_, err = tx.ExecContext(ctx, `UPDATE wake_jobs SET state='claimed',claimed=? WHERE id=?`,
		j.ClaimedAt, j.ID)
	return err
}

func finishWake(ctx context.Context, tx *sql.Tx, m machineRecord, req wire.WakeRuntimeRequest, now time.Time) (*wire.WakeJob, error) {
	j, err := scanWake(tx.QueryRowContext(ctx, `SELECT `+wakeColumns+` FROM wake_jobs WHERE id=? AND proxy=? AND proxy_version=? AND site=? AND test_device=?`,
		req.ID, m.ID, m.Version, req.Site, req.TestDevice))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, notFound()
	}
	if err != nil || j.State != wire.WakeClaimed || j.TestReceipt != nil {
		return j, err
	}
	var receipt wire.WakeTestReceipt
	forwarded := req.Reason == ""
	if req.TestReceipt != nil {
		receipt = *req.TestReceipt
		j.TestReceipt = &receipt
		forwarded = receipt.Forwarded
		if !forwarded && receipt.Provider == wire.WakeTestProviderRejected {
			j.State, j.Reason = wire.WakeFailed, wire.WakeTestRejected
		}
	} else if !forwarded {
		j.State, j.Reason = wire.WakeFailed, req.Reason
	}
	if forwarded {
		j.State, j.SentAt = wire.WakeSent, now.Unix()
	}
	var proof string
	if forwarded || receipt.Provider == wire.WakeTestProviderConfirmed {
		proof, err = auth.NewUUID()
		if err != nil {
			return nil, err
		}
	}
	// A receipt can arrive after the grant if the write happened on time.
	// The transaction above has already enforced the overall job deadline.
	_, err = tx.ExecContext(ctx, `UPDATE wake_jobs SET state=?,reason=?,sent=?,proof=?,
        test_provider=?,test_forwarded=?,test_power=? WHERE id=?`,
		j.State, j.Reason, j.SentAt, proof, receipt.Provider, receipt.Forwarded, receipt.Power, j.ID)
	return j, err
}

func wakeHeartbeat(ctx context.Context, tx *sql.Tx, m machineRecord, proof string, now int64) (string, error) {
	if proof != "" {
		_, err := tx.ExecContext(ctx, `UPDATE wake_jobs SET state='online',online=?,proof=''
			WHERE proof=? AND target=? AND target_version=? AND state IN ('claimed','sent') AND expires>?`, now, proof, m.ID, m.Version, now)
		if err != nil {
			return "", err
		}
	}
	var challenge string
	err := tx.QueryRowContext(ctx, `SELECT proof FROM wake_jobs WHERE target=? AND target_version=? AND state IN ('claimed','sent') AND proof<>'' AND expires>?`,
		m.ID, m.Version, now).Scan(&challenge)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return challenge, err
}
