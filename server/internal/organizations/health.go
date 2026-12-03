package organizations

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

type MachineHealth struct {
	Name, Presence, Sample, DiskState string
	Enabled                           bool
	QuietUntil, CollectedAt           int64
	DiskFree                          *int
	Inventory                         *wire.ManagedInventory
}

func (s *Service) MachineHealth(ctx context.Context, actor auth.Actor, org, id, action string) (MachineHealth, error) {
	var view MachineHealth
	if !wire.ValidUUID(org) || !wire.ValidDeviceUUID(id) {
		return view, invalid()
	}
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := requireManager(ctx, tx, org, actor.AccountID); err != nil {
			return err
		}
		res, err := Machine(ctx, tx, org, id)
		if err != nil {
			return err
		}
		now := s.Clock.Now().Unix()
		switch action {
		case "", "export":
			view, err = readHealth(ctx, tx, res, now)
			if err != nil || action == "" {
				return err
			}
		default:
			result, err := changeHealth(ctx, tx, res, action, now)
			if err != nil {
				return err
			}
			if changed, err := result.RowsAffected(); err != nil || changed == 0 {
				return err
			}
		}
		return s.Audit.Write(ctx, tx, audit.Entry{ActorKind: "account", ActorID: actor.AccountID, AccountID: actor.AccountID,
			Action: "organization.health." + action, Target: id, OrganizationID: org, OrganizationResource: id, IP: actor.IP, Outcome: "ok"})
	})
	return view, err
}

func changeHealth(ctx context.Context, tx *sql.Tx, res Resource, action string, now int64) (sql.Result, error) {
	switch action {
	case "enable":
		return tx.ExecContext(ctx, `INSERT INTO organization_machine_health(machine_id,organization_id,epoch,service_online,enabled_after_audit_id)
			SELECT id,?,?,online_until>?,(SELECT COALESCE(MAX(id),0) FROM audit) FROM managed_machines WHERE id=? ON CONFLICT DO NOTHING`,
			res.OrganizationID, rand.Text(), now, res.MachineID)
	case "disable":
		return tx.ExecContext(ctx, `DELETE FROM organization_machine_health WHERE machine_id=?`, res.MachineID)
	case "quiet", "resume":
		until := int64(0)
		if action == "quiet" {
			until = now + 3600
		}
		return tx.ExecContext(ctx, `UPDATE organization_machine_health SET quiet_until=?
			WHERE machine_id=? AND quiet_until<>?`, until, res.MachineID, until)
	default:
		return nil, invalid()
	}
}

func readHealth(ctx context.Context, tx *sql.Tx, res Resource, now int64) (MachineHealth, error) {
	view := MachineHealth{Presence: "unknown", Sample: "unknown"}
	var lastSeen, onlineUntil int64
	if err := tx.QueryRowContext(ctx, `SELECT d.name,m.last_seen_at,m.online_until FROM managed_machines m
		JOIN devices d ON d.uuid=m.device_uuid WHERE m.id=?`, res.MachineID).
		Scan(&view.Name, &lastSeen, &onlineUntil); err != nil {
		return view, err
	}
	switch {
	case onlineUntil > now:
		view.Presence = "online"
	case lastSeen > 0:
		view.Presence = "offline"
	}
	var received int64
	var inventory string
	err := tx.QueryRowContext(ctx, `SELECT quiet_until,received_at,collected_at,inventory,disk_free,disk_state
		FROM organization_machine_health WHERE machine_id=? AND organization_id=?`, res.MachineID, res.OrganizationID).
		Scan(&view.QuietUntil, &received, &view.CollectedAt, &inventory, &view.DiskFree, &view.DiskState)
	if errors.Is(err, sql.ErrNoRows) {
		return view, nil
	}
	if err != nil {
		return view, err
	}
	view.Enabled = true
	if inventory != "" {
		if err := json.Unmarshal([]byte(inventory), &view.Inventory); err != nil {
			return view, err
		}
	}
	switch {
	case received == 0:
	case view.Presence != "online" || now-received >= 15*60:
		view.Sample = "expired"
	case view.DiskFree == nil:
		view.Sample = "failed"
	default:
		view.Sample = "current"
	}
	if view.Sample != "current" {
		view.DiskFree, view.DiskState = nil, ""
	}
	if view.QuietUntil <= now {
		view.QuietUntil = 0
	}
	return view, nil
}
