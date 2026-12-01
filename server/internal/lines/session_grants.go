package lines

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"slices"
	"strings"

	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

type SessionGrant struct {
	Instance string
	Address  string
	Port     uint16
}

type GrantSelection struct {
	ForcedInstanceID string
	LegacyOnly       bool
	ViewerLatencies  map[string]int
	HostLatencies    map[string]int
	ViewerRunning    map[string]bool
	HostRunning      map[string]bool
}

func (s *Service) CanGrant(ctx context.Context) (bool, error) {
	items, err := instances(ctx, s.db)
	for _, item := range items {
		if item.GrantsEnabled && item.MaxActiveGrants > 0 && s.available(item.Instance) {
			return true, nil
		}
	}
	return false, err
}

func (s *Service) ReserveSessionGrant(ctx context.Context, tx *sql.Tx, session string, viewer, host auth.Actor, port uint16, expires int64, opts ...GrantSelection) (string, error) {
	var sel GrantSelection
	if len(opts) > 0 {
		sel = opts[0]
	}
	rows, err := tx.QueryContext(ctx, `SELECT src.hs_instance_id,src.line_id,src.ip,dst.ip FROM device_nodes src
		JOIN account_hs sa ON sa.account_id=src.account_id AND sa.instance_id=src.hs_instance_id
		JOIN accounts va ON va.id=sa.account_id AND COALESCE(json_extract(va.perms_json,'$.platformNetwork'),1)=1
		JOIN device_nodes dst ON dst.hs_instance_id=src.hs_instance_id
		JOIN account_hs da ON da.account_id=dst.account_id AND da.instance_id=dst.hs_instance_id
		JOIN accounts ha ON ha.id=da.account_id AND COALESCE(json_extract(ha.perms_json,'$.platformNetwork'),1)=1
		WHERE src.device_uuid=? AND src.account_id=? AND src.hs_instance_id IS NOT NULL AND src.verified=1
		AND dst.device_uuid=? AND dst.account_id=? AND dst.hs_instance_id IS NOT NULL AND dst.verified=1
		ORDER BY src.hs_instance_id`,
		viewer.DeviceUUID, viewer.AccountID, host.DeviceUUID, host.AccountID)
	if err != nil {
		return "", err
	}
	type grantCandidate struct {
		id, lineID, source, target string
		activeGrants               int
		viewerMs, hostMs           int
	}
	var raw []grantCandidate
	for rows.Next() {
		var c grantCandidate
		if err := rows.Scan(&c.id, &c.lineID, &c.source, &c.target); err != nil {
			rows.Close()
			return "", err
		}
		if sel.ForcedInstanceID != "" && c.id != sel.ForcedInstanceID {
			continue
		}
		if sel.LegacyOnly && c.lineID != Platform {
			continue
		}
		if len(sel.ViewerRunning) > 0 && !sel.ViewerRunning[c.id] {
			continue
		}
		if len(sel.HostRunning) > 0 && !sel.HostRunning[c.id] {
			continue
		}
		raw = append(raw, c)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return "", err
	}
	rows.Close()
	if len(raw) == 0 {
		return "", nil
	}
	now := s.clock.Now().Unix()
	var eligible []grantCandidate
	for _, c := range raw {
		item, err := instance(ctx, tx, c.id)
		if err != nil {
			return "", err
		}
		if !item.GrantsEnabled || !s.available(item.Instance) {
			continue
		}
		var count int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM hs_grants WHERE instance_id=? AND expires_at>?`, c.id, now).Scan(&count); err != nil {
			return "", err
		}
		if count >= item.MaxActiveGrants {
			continue
		}
		c.activeGrants = count
		c.viewerMs = sel.ViewerLatencies[c.id]
		c.hostMs = sel.HostLatencies[c.id]
		eligible = append(eligible, c)
	}
	if len(eligible) == 0 {
		return "", nil
	}
	slices.SortFunc(eligible, func(a, b grantCandidate) int {
		aBoth := a.viewerMs > 0 && a.hostMs > 0
		bBoth := b.viewerMs > 0 && b.hostMs > 0
		if aBoth != bBoth {
			if aBoth {
				return -1
			}
			return 1
		}
		if aBoth {
			if sumA, sumB := a.viewerMs+a.hostMs, b.viewerMs+b.hostMs; sumA != sumB {
				return sumA - sumB
			}
			if maxA, maxB := max(a.viewerMs, a.hostMs), max(b.viewerMs, b.hostMs); maxA != maxB {
				return maxA - maxB
			}
		}
		aOne := a.viewerMs > 0 || a.hostMs > 0
		bOne := b.viewerMs > 0 || b.hostMs > 0
		if aOne != bOne {
			if aOne {
				return -1
			}
			return 1
		}
		if aOne {
			latA := max(a.viewerMs, a.hostMs)
			latB := max(b.viewerMs, b.hostMs)
			if latA != latB {
				return latA - latB
			}
		}
		if a.activeGrants != b.activeGrants {
			return a.activeGrants - b.activeGrants
		}
		return strings.Compare(a.id, b.id)
	})
	chosen := eligible[0]
	_, err = tx.ExecContext(ctx, `INSERT INTO hs_grants(id,instance_id,src_ip,dst_ip,dst_port,expires_at) VALUES(?,?,?,?,?,?)`,
		session, chosen.id, chosen.source, chosen.target, port, expires)
	return chosen.id, err
}

// Live grants keep their original endpoints and ownership. A new verified overlay address must reconnect.
const liveSessionGrants = ` FROM hs_grants g JOIN sessions x ON x.id=g.id
	JOIN devices v ON v.uuid=x.viewer_device AND v.account_id=x.viewer_account AND v.presence_epoch=x.viewer_epoch AND v.status='active'
	JOIN devices h ON h.uuid=x.host_device AND h.account_id=x.host_account AND h.presence_epoch=x.host_epoch AND h.status='active'
	JOIN accounts va ON va.id=v.account_id AND va.status='active'
		AND COALESCE(json_extract(va.perms_json,'$.idConnectOut'),1)=1 AND COALESCE(json_extract(va.perms_json,'$.platformNetwork'),1)=1
	JOIN accounts ha ON ha.id=h.account_id AND ha.status='active'
		AND COALESCE(json_extract(ha.perms_json,'$.idConnectIn'),1)=1 AND COALESCE(json_extract(ha.perms_json,'$.platformNetwork'),1)=1
	JOIN device_nodes src ON src.device_uuid=v.uuid AND src.account_id=v.account_id AND src.hs_instance_id=g.instance_id
		AND src.verified=1 AND src.ip=g.src_ip
	JOIN account_hs sa ON sa.account_id=v.account_id AND sa.instance_id=g.instance_id
	JOIN device_nodes dst ON dst.device_uuid=h.uuid AND dst.account_id=h.account_id AND dst.hs_instance_id=g.instance_id
		AND dst.verified=1 AND dst.ip=g.dst_ip
	JOIN account_hs da ON da.account_id=h.account_id AND da.instance_id=g.instance_id
	WHERE x.state<>'ended' AND x.expires_at>? AND g.expires_at>?`

func (s *Service) SessionGrant(ctx context.Context, db store.DBTX, session string, port uint16) (SessionGrant, error) {
	var grant SessionGrant
	now := s.clock.Now().Unix()
	err := db.QueryRowContext(ctx, `SELECT g.instance_id,g.dst_ip,g.dst_port`+liveSessionGrants+` AND g.id=? AND g.dst_port=?`, now, now, session, port).
		Scan(&grant.Instance, &grant.Address, &grant.Port)
	if err != nil {
		return SessionGrant{}, err
	}
	item, err := instance(ctx, db, grant.Instance)
	if err == nil && (!item.GrantsEnabled || !s.available(item.Instance)) {
		err = sql.ErrNoRows
	}
	if err == nil {
		var count int
		err = db.QueryRowContext(ctx, `SELECT count(*)`+liveSessionGrants+` AND g.instance_id=?`,
			now, now, grant.Instance).Scan(&count)
		if err == nil && count > item.MaxActiveGrants {
			err = sql.ErrNoRows
		}
	}
	return grant, err
}

func (s *Service) DeleteStaleSessionGrants(ctx context.Context, tx *sql.Tx, now int64, enabled bool) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `DELETE FROM hs_grants WHERE NOT ? OR id NOT IN (
		SELECT g.id`+liveSessionGrants+` AND EXISTS(SELECT 1 FROM hs_instances i
		WHERE i.id=g.instance_id AND i.enabled=1 AND i.grants_enabled=1)) RETURNING instance_id`, enabled, now, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Service) SyncSessionGrants(ctx context.Context, id string) (uint64, error) {
	s.grantSync.Lock()
	defer s.grantSync.Unlock()
	item, err := instance(ctx, s.db, id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !item.GrantsEnabled || !item.Enabled {
		return s.schedule(id, nil, true), nil
	}
	now := s.clock.Now().Unix()
	rows, err := s.db.QueryContext(ctx, `SELECT g.id,g.src_ip,g.dst_ip,g.dst_port`+liveSessionGrants+` AND g.instance_id=? ORDER BY g.id`, now, now, id)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var grants []Grant
	for rows.Next() {
		var g Grant
		var source, target string
		if err := rows.Scan(&g.ID, &source, &target, &g.Port); err != nil {
			return 0, err
		}
		sourceIP, sourceErr := netip.ParseAddr(source)
		targetIP, targetErr := netip.ParseAddr(target)
		if err := errors.Join(sourceErr, targetErr); err != nil {
			return s.schedule(id, nil, true), errors.New("invalid persisted session grant")
		}
		g.Source, g.Target = sourceIP, targetIP
		grants = append(grants, g)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(grants) > item.MaxActiveGrants {
		grants = nil
	}
	version, err := s.SetGrants(ctx, id, grants)
	if err != nil {
		return s.schedule(id, nil, true), err
	}
	return version, nil
}

func (s *Service) ActiveGrantCounts(ctx context.Context) (map[string]int, error) {
	now := s.clock.Now().Unix()
	rows, err := s.db.QueryContext(ctx, `SELECT g.instance_id,count(*)`+liveSessionGrants+` AND x.state IN ('offered','active')
		AND EXISTS(SELECT 1 FROM hs_instances i WHERE i.id=g.instance_id AND i.enabled=1 AND i.grants_enabled=1)
		GROUP BY g.instance_id`, now, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := make(map[string]int)
	for rows.Next() {
		var id string
		var count int
		if err := rows.Scan(&id, &count); err != nil {
			return nil, err
		}
		counts[id] = count
	}
	return counts, rows.Err()
}
