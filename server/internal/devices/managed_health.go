package devices

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"strconv"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
)

const (
	healthInterval = 5 * 60
	diskPressure   = 10
	diskRecovery   = 15
	healthBurst    = 30
)

func (s *Service) machineHealth(ctx context.Context, tx *sql.Tx, m machineRecord, req wire.ManagedMachineRuntimeRequest, now, previousUntil int64) (*wire.ManagedHealthGrant, error) {
	var grant wire.ManagedHealthGrant
	var org, state string
	var received, collected, quiet int64
	var notified bool
	err := tx.QueryRowContext(ctx, `SELECT h.epoch,h.inventory_hash,h.organization_id,h.disk_state,h.received_at,
		h.collected_at,h.quiet_until,h.notified_pressure FROM organization_machine_health h
		JOIN organization_machines r ON r.machine_id=h.machine_id AND r.organization_id=h.organization_id
		WHERE h.machine_id=? AND r.custodian_id=?`, m.ID, m.account).
		Scan(&grant.Epoch, &grant.InventoryHash, &org, &state, &received, &collected, &quiet, &notified)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil || received != 0 && now-received < healthInterval {
		return nil, err
	}
	sample := req.Health
	if sample == nil || previousUntil <= now || sample.Epoch != grant.Epoch ||
		sample.CollectedAt <= collected || sample.CollectedAt < now-90 || sample.CollectedAt > now+30 {
		return &grant, nil
	}
	if sample.Inventory != nil && !sample.Inventory.Valid() ||
		sample.DiskFree != nil && (*sample.DiskFree < 0 || *sample.DiskFree > 100) {
		return &grant, nil
	}
	inventory, hash := "", ""
	if sample.Inventory != nil {
		inventory, hash = sample.Inventory.Encode()
	}
	if sample.DiskFree != nil {
		switch free := *sample.DiskFree; {
		case free <= diskPressure:
			state = "pressure"
		case free >= diskRecovery && state == "pressure":
			state = "recovered"
		case state == "unknown":
			state = "normal"
		}
		if pressure := state == "pressure"; pressure != notified && quiet <= now {
			emitted, err := s.healthAlert(ctx, tx, m, org, now, pressure)
			if err != nil {
				return nil, err
			}
			if emitted {
				notified = pressure
			}
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE organization_machine_health SET received_at=?,collected_at=?,
		inventory=COALESCE(NULLIF(?,''),inventory),inventory_hash=COALESCE(NULLIF(?,''),inventory_hash),
		disk_free=?,disk_state=?,notified_pressure=? WHERE machine_id=?`,
		now, sample.CollectedAt, inventory, hash, sample.DiskFree, state, notified, m.ID)
	return nil, err
}

func (s *Service) healthAlert(ctx context.Context, tx *sql.Tx, m machineRecord, org string, now int64, pressure bool) (bool, error) {
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit WHERE organization_id=? AND at>?
		AND action IN ('organization.health.disk-pressure','organization.health.disk-recovered')`, org, now-healthInterval).Scan(&count); err != nil || count >= healthBurst {
		return false, err
	}
	action := "organization.health.disk-recovered"
	if pressure {
		action = "organization.health.disk-pressure"
	}
	return true, s.Audit.Write(ctx, tx, audit.Entry{ActorKind: "machine", ActorID: m.ID, AccountID: m.account,
		Action: action, Target: m.ID, OrganizationID: org, OrganizationResource: m.ID, Outcome: "ok", CorrelationID: m.ID + ":" + strconv.FormatInt(now, 10)})
}

func (s *Service) recordManagedPresence(ctx context.Context, tx *sql.Tx, id, account string, online bool, now int64) error {
	var org string
	var quiet int64
	epoch := ""
	if !online {
		epoch = rand.Text()
	}
	err := tx.QueryRowContext(ctx, `UPDATE organization_machine_health
		SET service_online=?,epoch=COALESCE(NULLIF(?,''),epoch)
		WHERE machine_id=? AND service_online<>? RETURNING organization_id,quiet_until`, online, epoch, id, online).Scan(&org, &quiet)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil || quiet > now {
		return err
	}
	action := "organization.health.agent-offline"
	if online {
		action = "organization.health.agent-online"
	}
	var count int
	var repeated bool
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(MAX(action=? AND organization_resource=?),0)
		FROM audit WHERE organization_id=? AND at>?
		AND action IN ('organization.health.agent-online','organization.health.agent-offline')`,
		action, id, org, now-healthInterval).Scan(&count, &repeated); err != nil || count >= healthBurst || repeated {
		return err
	}
	return s.Audit.Write(ctx, tx, audit.Entry{ActorKind: "machine", ActorID: id, AccountID: account,
		Action: action, Target: id, OrganizationID: org, OrganizationResource: id, Outcome: "ok", CorrelationID: id + ":" + strconv.FormatInt(now, 10)})
}
