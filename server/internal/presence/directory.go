package presence

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
)

type rawDeviceNode struct {
	lineID     string
	instanceID string
	ip         string
}

func (s *Service) Directory(ctx context.Context, actor auth.Actor) (wire.DirectoryResponse, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := s.clock.Now()
	settings, err := config.Read(ctx, s.db)
	if err != nil {
		return wire.DirectoryResponse{}, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT a.directory_rev,COALESCE(json_extract(a.perms_json,'$.idConnectIn'),1),
		COALESCE(json_extract(a.perms_json,'$.idConnectOut'),1),d.uuid,d.nid,d.name,d.platform,d.model,d.app_version,
		d.caps_json,d.native_device_id,COALESCE(d.last_seen_at,0),d.presence_epoch,n.line_id,n.hs_instance_id,n.ip,
		COALESCE(m.id,''),COALESCE(m.version,0),COALESCE(m.last_role,''),COALESCE(m.last_seen_at,0),COALESCE(m.online_until,0)
		FROM accounts a JOIN devices d ON d.account_id=a.id AND d.status='active'
		LEFT JOIN managed_machines m ON m.account_id=d.account_id AND m.device_uuid=d.uuid AND m.state='bound'
		LEFT JOIN settings server_settings ON server_settings.key='server'
		LEFT JOIN device_nodes n ON n.device_uuid=d.uuid AND n.account_id=d.account_id AND (
			(
				n.hs_instance_id IS NOT NULL AND n.verified=1
				AND COALESCE(json_extract(a.perms_json,'$.platformNetwork'),1)=1
				AND EXISTS(SELECT 1 FROM account_hs h WHERE h.account_id=d.account_id AND h.instance_id=n.hs_instance_id)
				AND EXISTS(SELECT 1 FROM hs_instances i WHERE i.id=n.hs_instance_id AND i.enabled=1)
			)
			OR (
				n.line_id<>'platform' AND n.verified=0 AND n.hs_instance_id IS NULL AND n.hs_node_id IS NULL
				AND COALESCE(json_extract(server_settings.value_json,'$.personalLines'),?)=1
				AND COALESCE(json_extract(a.perms_json,'$.personalLines'),1)=1
				AND EXISTS(
					SELECT 1 FROM account_lines line WHERE line.id=n.line_id AND line.account_id=d.account_id AND line.enabled=1
					AND (line.secret_expires_at IS NULL OR line.secret_expires_at>?)
				)
			)
		)
		WHERE a.id=? AND a.status='active' AND EXISTS(
			SELECT 1 FROM devices source WHERE source.uuid=? AND source.account_id=a.id AND source.status='active'
		) ORDER BY d.nid,n.line_id`, config.Defaults().PersonalLines, now.Unix(), actor.AccountID, actor.DeviceUUID)
	if err != nil {
		return wire.DirectoryResponse{}, err
	}
	defer rows.Close()
	reply := wire.DirectoryResponse{Devices: []wire.DirectoryDevice{}}
	rawNodes := make(map[string][]rawDeviceNode)
	requesterPublicNodes := false
	requesterLegacyInstance := ""
	for rows.Next() {
		var device wire.DirectoryDevice
		var permissions wire.IDConnectPermissions
		var caps string
		var epoch int64
		var machine wire.ManagedMachinePresence
		var line, instanceID, ip sql.NullString
		if err := rows.Scan(&reply.Rev, &permissions.In, &permissions.Out, &device.UUID, &device.NID, &device.Name, &device.Platform, &device.Model,
			&device.AppVersion, &caps, &device.NativeDeviceID, &device.LastSeen, &epoch, &line, &instanceID, &ip,
			&machine.ID, &machine.Version, &machine.LastRole, &machine.LastSeen, &machine.OnlineUntil); err != nil {
			return wire.DirectoryResponse{}, err
		}
		if reply.Permissions == nil {
			reply.Permissions = &permissions
		}
		if line.Valid {
			rawNodes[device.UUID] = append(rawNodes[device.UUID], rawDeviceNode{
				lineID: line.String, instanceID: instanceID.String, ip: ip.String,
			})
			if device.UUID == actor.DeviceUUID && instanceID.Valid && requesterLegacyInstance == "" {
				requesterLegacyInstance = instanceID.String
			}
		}
		if last := len(reply.Devices) - 1; last >= 0 && reply.Devices[last].UUID == device.UUID {
			continue
		}
		if err := json.Unmarshal([]byte(caps), &device.Caps); err != nil {
			return wire.DirectoryResponse{}, err
		}
		if device.UUID == actor.DeviceUUID {
			requesterPublicNodes = slices.Contains(device.Caps, wire.CapPublicNodes)
		}
		if current, found := s.observations[member{actor.AccountID, device.UUID}]; found && current.epoch == epoch {
			device.LastSeen = current.seen.Unix()
			if current.online(now) {
				updateOnline(&device, current.state)
			}
		}
		if machine.ID != "" {
			value := machine.At(now.Unix())
			device.ManagedMachine = &value
		}
		reply.Devices = append(reply.Devices, device)
	}
	if err := rows.Err(); err != nil {
		return wire.DirectoryResponse{}, err
	}
	rows.Close()
	if len(reply.Devices) == 0 {
		err := auth.RequireActive(ctx, s.db, actor)
		if err == nil {
			err = auth.Reject(wire.CodeUnavailable, "服务暂不可用")
		}
		return wire.DirectoryResponse{}, err
	}
	legacyInstance := ""
	if !requesterPublicNodes {
		mode, fixedNodeID, _ := settings.PublicNetwork.Effective()
		if mode == wire.PublicNetworkModeFixed && fixedNodeID != "" {
			legacyInstance = fixedNodeID
		} else if requesterLegacyInstance != "" {
			legacyInstance = requesterLegacyInstance
		} else {
			_ = s.db.QueryRowContext(ctx, `SELECT instance_id FROM account_hs WHERE account_id=? ORDER BY instance_id LIMIT 1`, actor.AccountID).Scan(&legacyInstance)
		}
	}
	nativeIDs := make(map[string]int, len(reply.Devices))
	accountIDs := make(map[string]bool, len(reply.Devices))
	for _, device := range reply.Devices {
		accountIDs[device.UUID] = true
		if device.NativeDeviceID != "" {
			nativeIDs[device.NativeDeviceID]++
		}
	}
	for i := range reply.Devices {
		device := &reply.Devices[i]
		id := device.NativeDeviceID
		if nativeIDs[id] > 1 || id != device.UUID && accountIDs[id] {
			device.NativeDeviceID = ""
		}
		if !device.Online {
			continue
		}
		nodes := rawNodes[device.UUID]
		if len(nodes) == 0 {
			continue
		}
		obs := s.observations[member{actor.AccountID, device.UUID}]
		device.Lines = projectDirectoryLines(nodes, obs.state, requesterPublicNodes, legacyInstance)
	}
	return reply, nil
}

// RunningPublicNodes returns nil when the device did not report per-instance
// availability. An empty non-nil map means no public route may be offered.
func RunningPublicNodes(multi bool, reported []wire.PresenceLine) map[string]bool {
	if !multi || reported == nil {
		return nil
	}
	running := make(map[string]bool)
	for _, line := range reported {
		if id, ok := wire.PlatformInstanceID(line.Line); ok && line.State == "running" {
			running[id] = true
		}
	}
	return running
}

func projectDirectoryLines(nodes []rawDeviceNode, state wire.PresenceRequest, requesterPublicNodes bool, legacyInstance string) []wire.DirectoryLine {
	runningPlatform := RunningPublicNodes(slices.Contains(state.Caps, wire.CapPublicNodes), state.Lines)
	latencies := make(map[string]int, len(state.Lines))
	for _, reported := range state.Lines {
		if reported.LatencyMs > 0 {
			latencies[reported.Line] = reported.LatencyMs
		}
	}
	seen := make(map[string]bool, len(nodes))
	var out []wire.DirectoryLine
	for _, node := range nodes {
		if node.instanceID != "" {
			if runningPlatform != nil && !runningPlatform[node.instanceID] {
				continue
			}
			lineID := "platform"
			var latencyMs int
			if requesterPublicNodes {
				lineID = wire.PlatformLineID(node.instanceID)
				if ms := latencies[lineID]; ms > 0 {
					latencyMs = ms
				} else if ms := latencies["platform"]; ms > 0 {
					latencyMs = ms
				}
			} else if node.instanceID != legacyInstance {
				continue
			}
			if seen[lineID] {
				continue
			}
			seen[lineID] = true
			out = append(out, wire.DirectoryLine{Line: lineID, IP: node.ip, LatencyMs: latencyMs})
			continue
		}
		if seen[node.lineID] {
			continue
		}
		seen[node.lineID] = true
		out = append(out, wire.DirectoryLine{Line: node.lineID, IP: node.ip})
	}
	return out
}

func updateOnline(device *wire.DirectoryDevice, state wire.PresenceRequest) {
	device.Online = true
	device.Sharing = &state.Sharing
	device.Port = state.Port
	device.UDP = &state.UDP
	device.AccountDirect = &state.AccountDirect
	device.PublicDirect = state.PublicDirect
	device.LAN = state.LAN
	device.Relay = state.Relay
	if state.IDConnect != nil {
		device.IDConnect = &wire.DirectoryIDConnect{Accept: state.IDConnect.Accept}
	}
}
