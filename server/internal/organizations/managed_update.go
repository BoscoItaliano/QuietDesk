package organizations

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

var windowsUpdateVersion = regexp.MustCompile(`^(0|[1-9][0-9]{0,4})(\.(0|[1-9][0-9]{0,4})){3}$`)

type UpdatePlan struct {
	ID, Group, Pilot string
	Targets          []string
	Package          wire.ManagedUpdatePackage
	StartsAt, EndsAt int64
}

type UpdateTarget struct {
	ID, Name, State string
	Wave            int
	Online          bool
}

type UpdateRollout struct {
	ID, Group, State string
	Package          wire.ManagedUpdatePackage
	StartsAt, EndsAt int64
	Wave             int
	Targets          []UpdateTarget
}

type UpdatePage struct {
	Rollouts []UpdateRollout
	Targets  []struct{ ID, Name, Group, GroupName string }
}

func (s *Service) PlanUpdate(ctx context.Context, actor auth.Actor, org string, plan UpdatePlan) error {
	pkg := &plan.Package
	pkg.SHA256, pkg.Signer = strings.ToLower(pkg.SHA256), strings.ToLower(pkg.Signer)
	if !wire.ValidUUID(org) || !wire.ValidUUID(plan.ID) || !wire.ValidUUID(plan.Group) ||
		len(plan.Targets) < 1 || len(plan.Targets) > 100 || !validUpdateVersion(pkg.Version) ||
		!updateHex(pkg.SHA256, 32) || !updateHex(pkg.Signer, 20) || plan.StartsAt <= 0 ||
		plan.EndsAt <= plan.StartsAt || plan.EndsAt-plan.StartsAt > 7*86400 {
		return invalid()
	}
	seen := make(map[string]bool, len(plan.Targets))
	for _, id := range plan.Targets {
		if !wire.ValidDeviceUUID(id) || seen[id] {
			return invalid()
		}
		seen[id] = true
	}
	if !seen[plan.Pilot] {
		return invalid()
	}
	plan.Targets = slices.Clone(plan.Targets)
	slices.Sort(plan.Targets)
	encoded, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(encoded)
	fingerprint := hex.EncodeToString(digest[:])
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := requireManager(ctx, tx, org, actor.AccountID); err != nil {
			return err
		}
		var previous string
		err := tx.QueryRowContext(ctx, `SELECT request_hash FROM organization_update_rollouts WHERE id=? AND organization_id=?`, plan.ID, org).Scan(&previous)
		if err == nil {
			if fingerprint != previous {
				return conflict("此更新请求已用于其他计划")
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		now := s.Clock.Now().Unix()
		if plan.EndsAt <= now {
			return conflict("维护窗口已结束")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE organization_update_rollouts SET state='expired'
			WHERE organization_id=? AND state='active' AND ends_at<=?`, org, now); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO organization_update_rollouts
			(id,organization_id,group_id,version,sha256,signer,starts_at,ends_at,request_hash)
			VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`, plan.ID, org, plan.Group, pkg.Version, pkg.SHA256,
			pkg.Signer, plan.StartsAt, plan.EndsAt, fingerprint)
		if err := updateChanged(result, err); err != nil {
			return err
		}
		next := 0
		for _, id := range plan.Targets {
			wave := 0
			if id != plan.Pilot {
				wave = 1 + next/10
				next++
			}
			result, err := tx.ExecContext(ctx, `INSERT INTO organization_update_targets(rollout_id,machine_id,binding,wave,name)
				SELECT ?,id,binding,?,name FROM organization_update_eligible
				WHERE organization_id=? AND group_id=? AND id=?`, plan.ID, wave, org, plan.Group, id)
			if err := updateChanged(result, err); err != nil {
				return err
			}
		}
		return s.updateAudit(ctx, tx, actor, org, plan.ID, "approve")
	})
}

func validUpdateVersion(value string) bool {
	if !windowsUpdateVersion.MatchString(value) {
		return false
	}
	for _, part := range strings.Split(value, ".") {
		if _, err := strconv.ParseUint(part, 10, 16); err != nil {
			return false
		}
	}
	return true
}

func (r UpdateRollout) Window() string {
	return time.Unix(r.StartsAt, 0).UTC().Format("2006-01-02 15:04") + " – " + time.Unix(r.EndsAt, 0).UTC().Format("2006-01-02 15:04 UTC")
}

func (r UpdateRollout) HasNext() bool {
	return len(r.Targets) != 0 && r.Targets[len(r.Targets)-1].Wave > r.Wave
}

func updateHex(value string, size int) bool {
	_, err := hex.DecodeString(value)
	return len(value) == size*2 && err == nil
}

func updateChanged(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return conflict("计划已变更、已有进行中的计划，或所选设备不再符合条件")
	}
	return err
}

func (s *Service) updateAudit(ctx context.Context, tx *sql.Tx, actor auth.Actor, org, id, action string) error {
	return s.Audit.Write(ctx, tx, audit.Entry{ActorKind: "account", ActorID: actor.AccountID, AccountID: actor.AccountID,
		Action: "organization.update." + action, Target: id, OrganizationID: org, OrganizationResource: id, IP: actor.IP, Outcome: "ok"})
}

func (s *Service) ChangeUpdate(ctx context.Context, actor auth.Actor, org, id, action string, wave int) error {
	if !wire.ValidUUID(org) || !wire.ValidUUID(id) || wave < 0 {
		return invalid()
	}
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := requireManager(ctx, tx, org, actor.AccountID); err != nil {
			return err
		}
		var result sql.Result
		var err error
		now := s.Clock.Now().Unix()
		switch action {
		case "advance":
			result, err = tx.ExecContext(ctx, `UPDATE organization_update_rollouts AS u SET wave=wave+1
				WHERE id=? AND organization_id=? AND wave=? AND state='active' AND starts_at<=? AND ends_at>?
				AND (u.wave>0 OR EXISTS(SELECT 1 FROM organization_update_targets WHERE rollout_id=u.id AND wave=0 AND state='succeeded'))
				AND EXISTS(SELECT 1 FROM organization_update_targets WHERE rollout_id=u.id AND wave=u.wave+1)
				AND NOT EXISTS(SELECT 1 FROM organization_update_targets t LEFT JOIN managed_machines m ON m.id=t.machine_id
				    WHERE t.rollout_id=u.id AND (t.state='running' OR (t.wave=u.wave AND t.state IN ('queued','ready')
				        AND m.version=t.binding AND m.online_until>?)))`, id, org, wave, now, now, now)
		case "stop":
			result, err = tx.ExecContext(ctx, `UPDATE organization_update_rollouts SET state='stopped'
				WHERE id=? AND organization_id=? AND state='active'`, id, org)
		default:
			return invalid()
		}
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count == 0 {
			var state string
			var current int
			err := tx.QueryRowContext(ctx, `SELECT wave,state FROM organization_update_rollouts WHERE id=? AND organization_id=?`,
				id, org).Scan(&current, &state)
			if err != nil {
				return found(err)
			}
			if action == "advance" && current > wave || action == "stop" && state == "stopped" {
				return nil
			}
			return conflict("当前批次尚未满足放行条件，或计划已结束")
		}
		return s.updateAudit(ctx, tx, actor, org, id, action)
	})
}

func (s *Service) MachineUpdate(ctx context.Context, id string, key ed25519.PublicKey, req wire.ManagedUpdateRequest) (wire.ManagedUpdateReply, error) {
	var reply wire.ManagedUpdateReply
	if !wire.ValidUUID(req.Rollout) || req.Binding <= 0 {
		return reply, invalid()
	}
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		var org, state string
		var wave, targetWave int
		var onlineUntil int64
		err := tx.QueryRowContext(ctx, `SELECT u.organization_id,u.state,u.wave,u.version,u.sha256,u.signer,u.starts_at,u.ends_at,
			t.wave,t.state,m.online_until
			FROM organization_update_rollouts u JOIN organization_update_targets t ON t.rollout_id=u.id
			JOIN organization_machines r ON r.machine_id=t.machine_id AND r.organization_id=u.organization_id AND r.group_id=u.group_id
			JOIN managed_machines m ON m.id=r.machine_id AND m.state='bound' AND m.account_id=r.custodian_id AND m.sign_pub=? AND m.version=t.binding
			JOIN devices d ON d.uuid=m.device_uuid AND d.status='active'
			JOIN accounts a ON a.id=m.account_id AND a.status='active'
			WHERE u.id=? AND t.machine_id=? AND t.binding=?`, []byte(key), req.Rollout, id, req.Binding).
			Scan(&org, &state, &wave, &reply.Package.Version, &reply.Package.SHA256, &reply.Package.Signer,
				&reply.StartsAt, &reply.EndsAt, &targetWave, &reply.State, &onlineUntil)
		if err != nil {
			return found(err)
		}
		if req.Action == "inspect" {
			return nil
		}
		if req.Package == nil || *req.Package != reply.Package {
			return invalid()
		}
		now := s.Clock.Now().Unix()
		next := reply.State
		switch req.Action {
		case "ready", "preflight-failed":
			if state != "active" || now >= reply.EndsAt {
				return conflict("计划已停止或维护窗口已结束")
			}
			if reply.State != "queued" && reply.State != "ready" {
				return nil
			}
			next = "ready"
			if req.Action == "preflight-failed" {
				next = "failed"
			}
		case "claim", "confirm":
			if state != "active" || now < reply.StartsAt || now+15 >= reply.EndsAt ||
				onlineUntil <= now || targetWave > wave || reply.State != "ready" {
				return nil
			}
			var prior string
			err := tx.QueryRowContext(ctx, `SELECT t.state FROM organization_update_targets t
				JOIN organization_update_rollouts u ON u.id=t.rollout_id
				WHERE (t.state='running' AND (t.rollout_id=? OR t.machine_id=?))
				   OR (t.state='succeeded' AND t.machine_id=? AND u.sha256=?)
				ORDER BY t.state LIMIT 1`, req.Rollout, id, id, reply.Package.SHA256).Scan(&prior)
			if err == nil {
				if prior == "succeeded" && req.Action == "confirm" {
					next = "succeeded"
				}
			} else if errors.Is(err, sql.ErrNoRows) {
				if req.Action == "confirm" {
					next = "succeeded"
				} else {
					next, reply.Permit = "running", true
					reply.PermitSeconds = min(reply.EndsAt-now, 60)
				}
			} else {
				return err
			}
		case "succeeded", "failed":
			if reply.State == req.Action {
				return nil
			}
			if reply.State != "running" {
				return conflict("此设备没有待确认的安装")
			}
			next = req.Action
		default:
			return invalid()
		}
		if next == reply.State {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `UPDATE organization_update_targets SET state=? WHERE rollout_id=? AND machine_id=?`, next, req.Rollout, id); err != nil {
			return err
		}
		reply.State = next
		switch next {
		case "failed":
			_, err = tx.ExecContext(ctx, `UPDATE organization_update_rollouts SET state='stopped' WHERE id=? AND state='active'`, req.Rollout)
		case "succeeded":
			_, err = tx.ExecContext(ctx, `UPDATE organization_update_rollouts SET state='finished' WHERE id=? AND state='active'
				AND NOT EXISTS(SELECT 1 FROM organization_update_targets WHERE rollout_id=? AND state<>'succeeded')`, req.Rollout, req.Rollout)
		}
		if err != nil {
			return err
		}
		return s.Audit.Write(ctx, tx, audit.Entry{ActorKind: "machine", ActorID: id, Action: "organization.update." + req.Action,
			Target: req.Rollout, OrganizationID: org, OrganizationResource: id, Outcome: "ok"})
	})
	return reply, err
}

func (s *Service) Updates(ctx context.Context, actor auth.Actor, org string) (UpdatePage, error) {
	var page UpdatePage
	if !wire.ValidUUID(org) {
		return page, invalid()
	}
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := requireManager(ctx, tx, org, actor.AccountID); err != nil {
			return err
		}
		now := s.Clock.Now().Unix()
		rows, err := tx.QueryContext(ctx, `SELECT u.id,u.group_id,CASE WHEN u.state='active' AND u.ends_at<=? THEN 'expired' ELSE u.state END,
			u.version,u.sha256,u.signer,u.starts_at,u.ends_at,u.wave
			FROM organization_update_rollouts u WHERE u.organization_id=?
			ORDER BY (u.state='active' AND u.ends_at>?) DESC,u.starts_at DESC,u.id DESC LIMIT 20`, now, org, now)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var run UpdateRollout
			if err := rows.Scan(&run.ID, &run.Group, &run.State, &run.Package.Version, &run.Package.SHA256, &run.Package.Signer,
				&run.StartsAt, &run.EndsAt, &run.Wave); err != nil {
				return err
			}
			page.Rollouts = append(page.Rollouts, run)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for i := range page.Rollouts {
			run := &page.Rollouts[i]
			rows, err := tx.QueryContext(ctx, `SELECT t.machine_id,t.name,t.state,t.wave,
				COALESCE(m.online_until>? AND m.version=t.binding AND r.machine_id IS NOT NULL,0)
				FROM organization_update_targets t LEFT JOIN managed_machines m ON m.id=t.machine_id
				LEFT JOIN organization_machines r ON r.machine_id=t.machine_id AND r.organization_id=? AND r.group_id=?
				WHERE t.rollout_id=? ORDER BY t.wave,t.name,t.machine_id`, now, org, run.Group, run.ID)
			if err != nil {
				return err
			}
			for rows.Next() {
				var target UpdateTarget
				if err := rows.Scan(&target.ID, &target.Name, &target.State, &target.Wave, &target.Online); err != nil {
					rows.Close()
					return err
				}
				run.Targets = append(run.Targets, target)
			}
			if err := rows.Err(); err != nil {
				return err
			}
		}
		rows, err = tx.QueryContext(ctx, `SELECT id,name,group_id,group_name FROM organization_update_eligible
			WHERE organization_id=? ORDER BY group_name,name,id`, org)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var target struct{ ID, Name, Group, GroupName string }
			if err := rows.Scan(&target.ID, &target.Name, &target.Group, &target.GroupName); err != nil {
				return err
			}
			page.Targets = append(page.Targets, target)
		}
		return rows.Err()
	})
	return page, err
}
