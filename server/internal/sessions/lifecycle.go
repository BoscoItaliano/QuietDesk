package sessions

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/events"
	"quietdesk/server/internal/presence"
	"quietdesk/server/internal/store"
)

type session struct {
	id                     string
	viewer, host           auth.Actor
	viewerEpoch, hostEpoch int64
	line                   bool
	relayNode              sql.NullString
	route                  wire.SessionRouteKind
	state                  string
	endedBy                sql.NullString
	expires                int64
	started, badSecret     sql.NullInt64
}

const sessionFields = `id,viewer_device,viewer_account,viewer_epoch,host_device,host_account,host_epoch,
	line,relay_node,route,state,ended_by,expires_at,started_at,bad_secret_at`

type scanner interface{ Scan(...any) error }

func scanSession(row scanner) (session, error) {
	var x session
	err := row.Scan(&x.id, &x.viewer.DeviceUUID, &x.viewer.AccountID, &x.viewerEpoch, &x.host.DeviceUUID, &x.host.AccountID, &x.hostEpoch,
		&x.line, &x.relayNode, &x.route, &x.state, &x.endedBy, &x.expires, &x.started, &x.badSecret)
	return x, err
}

func readSession(ctx context.Context, db store.DBTX, id string) (session, error) {
	x, err := scanSession(db.QueryRowContext(ctx, `SELECT `+sessionFields+` FROM sessions WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return session{}, notFound
	}
	return x, err
}

func (x session) parties(ctx context.Context, db store.DBTX) (viewer, host party, err error) {
	viewer, err = findParty(ctx, db, "WHERE d.uuid=?", x.viewer.DeviceUUID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return viewer, host, err
	}
	host, err = findParty(ctx, db, "WHERE d.uuid=?", x.host.DeviceUUID)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return viewer, host, err
}

func (x session) role(actor auth.Actor, viewer, host party) string {
	if viewer.matches(actor, x.viewerEpoch) && actor.DeviceUUID == x.viewer.DeviceUUID && actor.AccountID == x.viewer.AccountID {
		return "viewer"
	}
	if host.matches(actor, x.hostEpoch) && actor.DeviceUUID == x.host.DeviceUUID && actor.AccountID == x.host.AccountID {
		return "host"
	}
	return ""
}

func (x session) live(now int64) bool {
	return (x.state == "offered" || x.state == "active") && x.expires > now
}

func (s *Service) Heartbeat(ctx context.Context, actor auth.Actor, id string, request wire.SessionHeartbeatRequest) (wire.SessionHeartbeatResponse, error) {
	route := request.Route
	if route == "line:platform" {
		route = wire.SessionLine
	}
	if !wire.ValidSessionID(id) || (request.State != "connecting" && request.State != "active") || (route != wire.SessionLine && route != wire.SessionRelay) {
		return wire.SessionHeartbeatResponse{}, badRequest
	}
	err := s.transaction(ctx, func(tx *sql.Tx, lookup presence.Lookup) error {
		x, err := readSession(ctx, tx, id)
		if err != nil {
			return err
		}
		viewer, host, err := x.parties(ctx, tx)
		if err != nil {
			return err
		}
		now := s.Clock.Now().Unix()
		if !x.live(now) || x.role(actor, viewer, host) == "" || !viewer.matches(x.viewer, x.viewerEpoch) || !viewer.out ||
			!host.matches(x.host, x.hostEpoch) || !host.in {
			return notFound
		}
		settings, err := config.Read(ctx, tx)
		if err != nil {
			return err
		}
		if !settings.IDConnect {
			return notFound
		}
		status, sharing := host.target(lookup)
		extendGrant := false
		if x.line && sharing {
			_, err := s.Lines.SessionGrant(ctx, tx, id, status.Port)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			extendGrant = err == nil
		}
		if route == wire.SessionLine && !extendGrant || route == wire.SessionRelay && (!settings.PlatformRelay || !x.relayNode.Valid) {
			return notFound
		}
		expires := now + int64(heartbeatTTL/time.Second)
		if _, err := tx.ExecContext(ctx, `UPDATE sessions SET state='active',route=?,started_at=COALESCE(started_at,?),last_heartbeat_at=?,expires_at=? WHERE id=?`, route, now, now, expires, id); err != nil {
			return err
		}
		if extendGrant {
			_, err = tx.ExecContext(ctx, `UPDATE hs_grants SET expires_at=? WHERE id=?`, expires, id)
		}
		return err
	})
	return wire.SessionHeartbeatResponse{OK: err == nil, TTL: int(heartbeatTTL / time.Second)}, err
}

func (s *Service) End(ctx context.Context, actor auth.Actor, id string, request wire.EndSessionRequest) error {
	if !wire.ValidSessionID(id) || request.Seconds < 0 {
		return badRequest
	}
	switch request.Result {
	case wire.SessionOK, wire.SessionBadSecret, wire.SessionDenied, wire.SessionLocked, wire.SessionFailed, wire.SessionTimeout:
	default:
		return badRequest
	}
	var removed string
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		x, err := readSession(ctx, tx, id)
		if err != nil {
			return err
		}
		viewer, host, err := x.parties(ctx, tx)
		if err != nil {
			return err
		}
		role := x.role(actor, viewer, host)
		now := s.Clock.Now().Unix()
		if role == "" {
			return notFound
		}
		if !x.live(now) {
			if x.state == "ended" && x.endedBy.String == "viewer" && role == "host" && request.Result == wire.SessionBadSecret && x.expires > now && !x.badSecret.Valid {
				return s.badSecret(ctx, tx, x, actor, now)
			}
			return notFound
		}
		result := request.Result
		if role == "viewer" && result == wire.SessionBadSecret {
			result = wire.SessionFailed
		}
		removed, err = s.finish(ctx, tx, x, actor, role, result, now)
		if err == nil && result == wire.SessionBadSecret {
			err = s.badSecret(ctx, tx, x, actor, now)
		}
		return err
	})
	if err == nil && removed != "" {
		s.scheduleCleanup(ctx, removed)
	}
	return err
}

func deleteGrant(ctx context.Context, db store.DBTX, id string) (string, error) {
	var instance string
	err := db.QueryRowContext(ctx, `DELETE FROM hs_grants WHERE id=? RETURNING instance_id`, id).Scan(&instance)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return instance, err
}

func (s *Service) finish(ctx context.Context, tx *sql.Tx, x session, actor auth.Actor, role string, result wire.SessionResult, now int64) (string, error) {
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET state='ended',result=?,ended_by=?,ended_at=? WHERE id=?`, result, role, now, x.id); err != nil {
		return "", err
	}
	removed, err := deleteGrant(ctx, tx, x.id)
	if err != nil {
		return "", err
	}
	who := "service"
	if role != "service" {
		who = "device"
	}
	var seconds int64
	if x.started.Valid {
		seconds = max(0, now-x.started.Int64)
	}
	if err := (audit.Log{Clock: s.Clock}).Write(ctx, tx, audit.Entry{ActorKind: who, ActorID: actor.DeviceUUID, IP: actor.IP, Action: "session.end", Target: x.id,
		Detail: map[string]any{"result": result, "seconds": seconds, "route": x.route}}); err != nil {
		return "", err
	}
	for _, recipient := range []auth.Actor{x.viewer, x.host} {
		var eligible bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM devices WHERE uuid=? AND account_id=?)`, recipient.DeviceUUID, recipient.AccountID).Scan(&eligible); err != nil {
			return "", err
		}
		if eligible {
			if err := s.Events.Publish(ctx, tx, events.Notification{AccountID: recipient.AccountID, DeviceUUID: recipient.DeviceUUID, Type: wire.EventSessionEnded,
				Data: wire.SessionEndedEvent{Session: x.id, Reason: result}}); err != nil {
				return "", err
			}
		}
	}
	return removed, nil
}

func (s *Service) syncPolicy(ctx context.Context, id string) (uint64, error) {
	s.policies.Lock()
	defer s.policies.Unlock()
	version, err := s.Lines.SyncSessionGrants(ctx, id)
	if err != nil {
		if s.dirty == nil {
			s.dirty = make(map[string]struct{})
		}
		s.dirty[id] = struct{}{}
	} else {
		delete(s.dirty, id)
	}
	return version, err
}

func (s *Service) scheduleCleanup(ctx context.Context, id string) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, err := s.syncPolicy(cleanup, id)
	s.failure("reconcile grants", err)
}

func (s *Service) Sweep(ctx context.Context) error {
	now := s.Clock.Now().Unix()
	dirty := make(map[string]struct{})
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT `+sessionFields+` FROM sessions x WHERE state<>'ended' AND
			(expires_at<=? OR NOT EXISTS(SELECT 1 FROM devices v JOIN accounts a ON a.id=v.account_id
			WHERE v.uuid=x.viewer_device AND v.account_id=x.viewer_account AND v.presence_epoch=x.viewer_epoch AND v.status='active'
			AND a.status='active' AND COALESCE(json_extract(a.perms_json,'$.idConnectOut'),1)=1)
			OR NOT EXISTS(SELECT 1 FROM devices h JOIN accounts a ON a.id=h.account_id
			WHERE h.uuid=x.host_device AND h.account_id=x.host_account AND h.presence_epoch=x.host_epoch AND h.status='active'
			AND a.status='active' AND COALESCE(json_extract(a.perms_json,'$.idConnectIn'),1)=1))`, now)
		if err != nil {
			return err
		}
		var expired []session
		for rows.Next() {
			x, err := scanSession(rows)
			if err != nil {
				rows.Close()
				return err
			}
			expired = append(expired, x)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for _, x := range expired {
			var removed string
			if x.state == "preparing" {
				removed, err = deleteGrant(ctx, tx, x.id)
				if err == nil {
					_, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE id=?`, x.id)
				}
			} else {
				result := wire.SessionFailed
				if x.expires <= now {
					result = wire.SessionTimeout
				}
				removed, err = s.finish(ctx, tx, x, auth.Actor{}, "service", result, now)
			}
			if err != nil {
				return err
			}
			if removed != "" {
				dirty[removed] = struct{}{}
			}
		}
		settings, err := config.Read(ctx, tx)
		if err != nil {
			return err
		}
		removed, err := s.Lines.DeleteStaleSessionGrants(ctx, tx, now, settings.IDConnect)
		if err != nil {
			return err
		}
		for _, id := range removed {
			dirty[id] = struct{}{}
		}
		limits := settings.Limits
		window := max(limits.SessionAccount.Seconds, limits.SessionTarget.Seconds, limits.SessionDevice.Seconds, limits.SessionIP.Seconds)
		if _, err := tx.ExecContext(ctx, `DELETE FROM session_attempts WHERE at<=?`, now-int64(window)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM session_blocks WHERE until<=?`, now); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE state='ended' AND ended_at<=?
			AND COALESCE(bad_secret_at,0)<=?`, now-int64(settings.AuditDays)*86400, now-86400)
		return err
	})
	if err != nil {
		return err
	}
	s.policies.Lock()
	for id := range s.dirty {
		dirty[id] = struct{}{}
	}
	s.policies.Unlock()
	for id := range dirty {
		_, policyErr := s.syncPolicy(ctx, id)
		err = errors.Join(err, policyErr)
	}
	return err
}

func (s *Service) Restore(ctx context.Context) error {
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE state='preparing'`); err != nil {
		return err
	}
	err := s.Sweep(ctx)
	instances, listErr := s.Lines.ListInstances(ctx)
	err = errors.Join(err, listErr)
	for _, item := range instances {
		_, policyErr := s.syncPolicy(ctx, item.ID)
		err = errors.Join(err, policyErr)
	}
	return err
}

func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(sweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.failure("expire sessions", s.Sweep(ctx))
		}
	}
}
