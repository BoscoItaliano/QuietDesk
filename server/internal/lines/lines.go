package lines

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/events"
	"quietdesk/server/internal/headscale"
	"quietdesk/server/internal/store"
)

type device struct {
	host    string
	enabled bool
}

type assignment struct {
	instance string
	userID   string
	userName string
}

func deviceAccess(ctx context.Context, db store.DBTX, actor auth.Actor) (device, error) {
	var nid int
	var permissions string
	err := db.QueryRowContext(ctx, `SELECT d.nid,a.perms_json FROM devices d JOIN accounts a ON a.id=d.account_id
		WHERE d.uuid=? AND d.account_id=? AND d.status='active' AND a.status='active'`,
		actor.DeviceUUID, actor.AccountID).Scan(&nid, &permissions)
	if errors.Is(err, sql.ErrNoRows) {
		return device{}, auth.Reject(wire.CodeDeviceRevoked, "设备已被移除")
	}
	if err != nil {
		return device{}, err
	}
	p := struct {
		PlatformNetwork bool `json:"platformNetwork"`
	}{PlatformNetwork: true}
	if err := json.Unmarshal([]byte(permissions), &p); err != nil {
		return device{}, err
	}
	return device{host: "qd-" + strconv.Itoa(nid), enabled: p.PlatformNetwork}, nil
}

func readAssignment(ctx context.Context, db store.DBTX, account string) (assignment, error) {
	var a assignment
	err := db.QueryRowContext(ctx, `SELECT instance_id,hs_user_id,hs_user_name FROM account_hs
		WHERE account_id=?`, account).Scan(&a.instance, &a.userID, &a.userName)
	return a, err
}

func (s *Service) available(item Instance) bool {
	return item.Enabled && item.healthy() && !s.expiredKey(item)
}

func (s *Service) acceptsAssignment(item storedInstance, hasReservation bool) bool {
	occupied := item.OccupiedAccounts()
	if hasReservation {
		occupied--
	}
	return s.available(item.Instance) && !item.Drain && occupied < item.MaxAccounts && item.Health.Nodes < item.MaxNodes
}

func (s *Service) candidate(ctx context.Context) (storedInstance, error) {
	items, err := instances(ctx, s.db)
	if err != nil {
		return storedInstance{}, err
	}
	slices.SortStableFunc(items, func(a, b storedInstance) int { return a.OccupiedAccounts() - b.OccupiedAccounts() })
	for _, item := range items {
		if s.acceptsAssignment(item, false) {
			return item, nil
		}
	}
	return storedInstance{}, sql.ErrNoRows
}

func (s *Service) List(ctx context.Context, actor auth.Actor) (wire.LinesResponse, error) {
	d, err := deviceAccess(ctx, s.db, actor)
	if err != nil {
		return wire.LinesResponse{}, err
	}
	revision, err := readRevision(ctx, s.db)
	if err != nil {
		return wire.LinesResponse{}, err
	}
	line := wire.Line{ID: Platform, Kind: Platform, Name: "公共网络", Enrollment: "managed", Priority: 20, Hostname: d.host}
	if !d.enabled {
		line.Reason = "disabled"
	} else if err := s.setPlatformAvailability(ctx, actor.AccountID, &line); err != nil {
		return wire.LinesResponse{}, err
	}
	personal, err := s.ListPersonal(ctx, actor.AccountID)
	if err != nil {
		return wire.LinesResponse{}, err
	}
	result := wire.LinesResponse{Rev: revision, Lines: []wire.Line{line}}
	for _, item := range personal.Lines {
		result.Lines = append(result.Lines, wire.Line{
			ID: item.ID, Kind: item.Kind, Name: item.Name, ControlURL: item.ControlURL,
			Enrollment: item.Enrollment, Priority: item.Priority, Available: item.Available,
			Reason: item.Reason, CredentialExpiresAt: item.CredentialExpiresAt,
		})
	}
	return result, nil
}

func (s *Service) setPlatformAvailability(ctx context.Context, accountID string, line *wire.Line) error {
	a, err := readAssignment(ctx, s.db, accountID)
	switch {
	case err == nil:
		item, err := instance(ctx, s.db, a.instance)
		if err != nil {
			return err
		}
		line.ControlURL = item.ControlURL
		switch {
		case !item.Enabled:
			line.Reason = "disabled"
		case !s.available(item.Instance):
			line.Reason = "unhealthy"
		default:
			line.Available = true
		}
	case errors.Is(err, sql.ErrNoRows):
		item, err := s.candidate(ctx)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			line.Reason = "capacity"
		case err != nil:
			return err
		default:
			line.ControlURL, line.Available = item.ControlURL, true
		}
	default:
		return err
	}
	return nil
}

func lineUnavailable() error {
	return auth.Reject(wire.CodeLineUnavailable, "公共网络线路不可用")
}

func upstreamError() error {
	return auth.Reject(wire.CodeUpstreamError, "无法访问公共网络服务")
}

func (s *Service) assign(ctx context.Context, actor auth.Actor) (assignment, headscale.Client, error) {
	s.changes.Lock()
	defer s.changes.Unlock()
	d, err := deviceAccess(ctx, s.db, actor)
	if err != nil {
		return assignment{}, headscale.Client{}, err
	}
	if !d.enabled {
		return assignment{}, headscale.Client{}, lineUnavailable()
	}
	a, err := readAssignment(ctx, s.db, actor.AccountID)
	var item storedInstance
	var newReservation bool
	if errors.Is(err, sql.ErrNoRows) {
		item, err = s.candidate(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return assignment{}, headscale.Client{}, auth.Reject(wire.CodeCapacity, "公共网络容量已满")
		}
		if err != nil {
			return assignment{}, headscale.Client{}, err
		}
		compact := strings.ReplaceAll(actor.AccountID, "-", "")
		if len(compact) < 12 {
			return assignment{}, headscale.Client{}, errors.New("invalid stored account ID")
		}
		a = assignment{instance: item.ID, userID: "pending:" + actor.AccountID, userName: "qd-" + compact[:12]}
		client, keyErr := s.client(item)
		if keyErr != nil {
			return assignment{}, headscale.Client{}, keyErr
		}
		existing, lookupErr := client.Users(ctx, a.userName)
		if lookupErr != nil || len(existing) != 0 {
			return assignment{}, headscale.Client{}, upstreamError()
		}
		err = store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
			if err := auth.RequireActive(ctx, tx, actor); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO account_hs(account_id,instance_id,hs_user_id,hs_user_name)
				VALUES(?,?,?,?)`, actor.AccountID, a.instance, a.userID, a.userName)
			return err
		})
		newReservation = err == nil
	} else if err == nil {
		item, err = instance(ctx, s.db, a.instance)
	}
	if err != nil {
		return assignment{}, headscale.Client{}, err
	}
	if !s.available(item.Instance) {
		return assignment{}, headscale.Client{}, lineUnavailable()
	}
	client, err := s.client(item)
	if err != nil {
		return assignment{}, headscale.Client{}, err
	}
	if headscale.ValidID(a.userID) {
		return a, client, nil
	}
	var owner headscale.User
	if !newReservation {
		matches, err := client.Users(ctx, a.userName)
		if err != nil || len(matches) > 1 {
			return assignment{}, headscale.Client{}, upstreamError()
		}
		if len(matches) == 1 {
			owner = matches[0]
		}
	}
	if owner.ID == "" {
		owner, err = client.CreateUser(ctx, a.userName)
	}
	if err != nil || owner.Name != a.userName || !headscale.ValidID(owner.ID) {
		return assignment{}, headscale.Client{}, upstreamError()
	}
	err = store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE account_hs SET hs_user_id=?
			WHERE account_id=? AND instance_id=? AND hs_user_id=?`, owner.ID, actor.AccountID, a.instance, a.userID)
		if err != nil {
			return err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if affected != 1 {
			return lineUnavailable()
		}
		revision, err := bumpRevision(ctx, tx)
		if err != nil {
			return err
		}
		return s.publishLinesChanged(ctx, tx, actor.AccountID, revision)
	})
	a.userID = owner.ID
	return a, client, err
}

func (s *Service) Enroll(ctx context.Context, actor auth.Actor) (wire.LineEnrollResponse, error) {
	a, client, err := s.assign(ctx, actor)
	if err != nil {
		return wire.LineEnrollResponse{}, err
	}
	version := s.schedule(a.instance, nil, false)
	if err := s.WaitForPolicy(ctx, a.instance, version); err != nil {
		return wire.LineEnrollResponse{}, upstreamError()
	}
	worker := s.worker(a.instance)
	worker.operation.Lock()
	defer worker.operation.Unlock()
	d, err := deviceAccess(ctx, s.db, actor)
	if err != nil {
		return wire.LineEnrollResponse{}, err
	}
	if !d.enabled {
		return wire.LineEnrollResponse{}, lineUnavailable()
	}
	if err := requireNoCleanup(ctx, s.db, a, d.host); err != nil {
		return wire.LineEnrollResponse{}, err
	}
	item, err := instance(ctx, s.db, a.instance)
	if err != nil {
		return wire.LineEnrollResponse{}, err
	}
	if !s.available(item.Instance) {
		return wire.LineEnrollResponse{}, lineUnavailable()
	}
	if err := s.checkNodeCapacity(ctx, a, d.host, client, item.MaxNodes); err != nil {
		return wire.LineEnrollResponse{}, err
	}
	expiry := s.clock.Now().Add(10 * time.Minute).Truncate(time.Second)
	key, err := client.CreateKey(ctx, a.userID, expiry)
	if err != nil {
		return wire.LineEnrollResponse{}, upstreamError()
	}
	err = store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		d, err := deviceAccess(ctx, tx, actor)
		if err != nil {
			return err
		}
		if !d.enabled {
			return lineUnavailable()
		}
		current, err := readAssignment(ctx, tx, actor.AccountID)
		if err != nil {
			return err
		}
		if current != a {
			return lineUnavailable()
		}
		if err := requireNoCleanup(ctx, tx, a, d.host); err != nil {
			return err
		}
		return recordKey(ctx, tx, a, actor, key, false)
	})
	if err != nil {
		// The key must be reclaimed even if the original request was cancelled.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if recordKey(cleanup, s.db, a, actor, key, true) != nil {
			_ = client.DeleteKey(cleanup, key.ID)
		}
		return wire.LineEnrollResponse{}, err
	}
	return wire.LineEnrollResponse{Mode: "authKey", AuthKey: key.Key, ExpiresAt: expiry.Unix(), ControlURL: item.ControlURL}, nil
}

func requireNoCleanup(ctx context.Context, db store.DBTX, a assignment, hostname string) error {
	var pending bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM hs_cleanup
		WHERE instance_id=? AND user_id=? AND (hostname=? OR hostname=''))`, a.instance, a.userID, hostname).Scan(&pending)
	if err == nil && pending {
		return lineUnavailable()
	}
	return err
}

func (s *Service) checkNodeCapacity(ctx context.Context, a assignment, hostname string, client headscale.Client, limit int) error {
	nodes, err := client.Nodes(ctx, "")
	if err != nil {
		return upstreamError()
	}
	type identity struct{ owner, hostname string }
	registered := map[identity]bool{}
	for _, node := range nodes {
		if node.User != nil {
			registered[identity{node.User.ID, node.Name}] = true
		}
	}
	// A registered device can replace an expired node key without reserving another node.
	wanted := identity{a.userID, hostname}
	if registered[wanted] {
		return nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT a.hs_user_id,'qd-' || d.nid FROM hs_issued_keys k
		JOIN account_hs a ON a.account_id=k.account_id AND a.instance_id=k.instance_id
		JOIN devices d ON d.uuid=k.device_uuid AND d.account_id=k.account_id
		WHERE k.instance_id=? AND k.expires_at>? AND k.revoke=0`, a.instance, s.clock.Now().Unix())
	if err != nil {
		return err
	}
	defer rows.Close()
	reservations := 0
	firstKey := true
	for rows.Next() {
		var pending identity
		if err := rows.Scan(&pending.owner, &pending.hostname); err != nil {
			return err
		}
		if !registered[pending] {
			reservations++
		}
		if pending == wanted {
			firstKey = false
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if firstKey && len(nodes)+reservations >= limit {
		return auth.Reject(wire.CodeCapacity, "公共网络容量已满")
	}
	return nil
}

func recordKey(ctx context.Context, db store.DBTX, a assignment, actor auth.Actor, key headscale.Key, revoke bool) error {
	_, err := db.ExecContext(ctx, `INSERT INTO hs_issued_keys
		(instance_id,key_id,device_uuid,account_id,expires_at,revoke) VALUES (?,?,?,?,?,?)`,
		a.instance, key.ID, actor.DeviceUUID, actor.AccountID, key.Expiration.Unix(), revoke)
	return err
}

var ipv4Overlay = netip.MustParsePrefix("100.64.0.0/10")
var ipv6Overlay = netip.MustParsePrefix("fd7a:115c:a1e0::/48")

func overlayIP(ip netip.Addr) bool {
	return ip.Zone() == "" && (ipv4Overlay.Contains(ip) || ipv6Overlay.Contains(ip))
}

func (s *Service) ReportNode(ctx context.Context, actor auth.Actor, input wire.LineNodeRequest) (wire.LineNodeResponse, error) {
	d, err := deviceAccess(ctx, s.db, actor)
	if err != nil {
		return wire.LineNodeResponse{}, err
	}
	if !d.enabled {
		return wire.LineNodeResponse{}, lineUnavailable()
	}
	ip, err := netip.ParseAddr(input.IP)
	if err != nil || len(input.Hostname) > 253 {
		return wire.LineNodeResponse{}, auth.Reject(wire.CodeBadRequest, "节点地址或主机名无效")
	}
	a, err := readAssignment(ctx, s.db, actor.AccountID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !headscale.ValidID(a.userID) {
		return wire.LineNodeResponse{}, lineUnavailable()
	}
	if err != nil {
		return wire.LineNodeResponse{}, err
	}
	worker := s.worker(a.instance)
	worker.operation.Lock()
	defer worker.operation.Unlock()
	item, err := instance(ctx, s.db, a.instance)
	if err != nil {
		return wire.LineNodeResponse{}, err
	}
	if !s.available(item.Instance) {
		return wire.LineNodeResponse{}, lineUnavailable()
	}
	var nodeID, verifiedIP string
	if input.Hostname == d.host && overlayIP(ip) {
		client, err := s.client(item)
		if err != nil {
			return wire.LineNodeResponse{}, err
		}
		nodes, err := client.Nodes(ctx, a.userName)
		if err != nil {
			return wire.LineNodeResponse{}, upstreamError()
		}
		for _, node := range nodes {
			if node.Name != d.host || node.User == nil || node.User.ID != a.userID || !headscale.ValidID(node.ID) {
				continue
			}
			for _, raw := range node.IPAddresses {
				if parsed, err := netip.ParseAddr(raw); err == nil && parsed == ip {
					if nodeID != "" && nodeID != node.ID {
						return wire.LineNodeResponse{}, upstreamError()
					}
					nodeID, verifiedIP = node.ID, parsed.String()
				}
			}
		}
	}
	verified := nodeID != ""
	err = store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		current, err := deviceAccess(ctx, tx, actor)
		if err != nil {
			return err
		}
		if !current.enabled {
			return lineUnavailable()
		}
		owner, err := readAssignment(ctx, tx, actor.AccountID)
		if err != nil {
			return err
		}
		if owner != a {
			return lineUnavailable()
		}
		if err := requireNoCleanup(ctx, tx, a, current.host); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO device_nodes
			(device_uuid,line_id,account_id,hs_instance_id,ip,hostname,hs_node_id,verified,updated_at)
			VALUES(?,?,?,?,?,?,nullif(?,''),?,?)
			ON CONFLICT(device_uuid,line_id) DO UPDATE SET account_id=excluded.account_id,hs_instance_id=excluded.hs_instance_id,
				ip=excluded.ip,hostname=excluded.hostname,hs_node_id=excluded.hs_node_id,verified=excluded.verified,updated_at=excluded.updated_at
				WHERE device_nodes.verified<>excluded.verified OR device_nodes.ip<>excluded.ip
					OR device_nodes.hs_node_id IS NOT excluded.hs_node_id OR device_nodes.account_id IS NOT excluded.account_id
					OR device_nodes.hs_instance_id IS NOT excluded.hs_instance_id`,
			actor.DeviceUUID, Platform, actor.AccountID, a.instance, verifiedIP, d.host, nodeID, verified, s.clock.Now().Unix())
		if err != nil {
			return err
		}
		if verified {
			if err := confirmMigrationNode(ctx, tx, actor, a.instance); err != nil {
				return err
			}
		}
		changed, err := result.RowsAffected()
		if err != nil || changed == 0 || s.events == nil {
			return err
		}
		return s.events.Publish(ctx, tx, events.Notification{AccountID: actor.AccountID,
			Type: wire.EventDirectoryChanged})
	})
	return wire.LineNodeResponse{OK: err == nil, Verified: verified && err == nil}, err
}
