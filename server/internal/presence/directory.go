package presence

import (
	"context"
	"database/sql"
	"encoding/json"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
)

func (s *Service) Directory(ctx context.Context, actor auth.Actor) (wire.DirectoryResponse, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := s.clock.Now()
	rows, err := s.db.QueryContext(ctx, `SELECT a.directory_rev,COALESCE(json_extract(a.perms_json,'$.idConnectIn'),1),
		COALESCE(json_extract(a.perms_json,'$.idConnectOut'),1),d.uuid,d.nid,d.name,d.platform,d.model,d.app_version,
		d.caps_json,d.native_device_id,COALESCE(d.last_seen_at,0),d.presence_epoch,n.line_id,n.ip
		FROM accounts a JOIN devices d ON d.account_id=a.id AND d.status='active'
		LEFT JOIN account_hs h ON h.account_id=d.account_id
		LEFT JOIN settings server_settings ON server_settings.key='server'
		LEFT JOIN device_nodes n ON n.device_uuid=d.uuid AND n.account_id=d.account_id AND (
			(n.line_id='platform' AND n.verified=1 AND n.hs_instance_id=h.instance_id)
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
	for rows.Next() {
		var device wire.DirectoryDevice
		var permissions wire.IDConnectPermissions
		var caps string
		var epoch int64
		var line, ip sql.NullString
		if err := rows.Scan(&reply.Rev, &permissions.In, &permissions.Out, &device.UUID, &device.NID, &device.Name, &device.Platform, &device.Model,
			&device.AppVersion, &caps, &device.NativeDeviceID, &device.LastSeen, &epoch, &line, &ip); err != nil {
			return wire.DirectoryResponse{}, err
		}
		if reply.Permissions == nil {
			reply.Permissions = &permissions
		}
		if last := len(reply.Devices) - 1; last >= 0 && reply.Devices[last].UUID == device.UUID {
			if reply.Devices[last].Online && line.Valid {
				reply.Devices[last].Lines = append(reply.Devices[last].Lines, wire.DirectoryLine{Line: line.String, IP: ip.String})
			}
			continue
		}
		if err := json.Unmarshal([]byte(caps), &device.Caps); err != nil {
			return wire.DirectoryResponse{}, err
		}
		if current, found := s.observations[member{actor.AccountID, device.UUID}]; found && current.epoch == epoch {
			device.LastSeen = current.seen.Unix()
			if current.online(now) {
				updateOnline(&device, current.state)
				if line.Valid {
					device.Lines = []wire.DirectoryLine{{Line: line.String, IP: ip.String}}
				}
			}
		}
		reply.Devices = append(reply.Devices, device)
	}
	if err := rows.Err(); err != nil {
		return wire.DirectoryResponse{}, err
	}
	if len(reply.Devices) == 0 {
		rows.Close()
		err := auth.RequireActive(ctx, s.db, actor)
		if err == nil {
			err = auth.Reject(wire.CodeUnavailable, "服务暂不可用")
		}
		return wire.DirectoryResponse{}, err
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
	}
	return reply, nil
}

func updateOnline(device *wire.DirectoryDevice, state wire.PresenceRequest) {
	device.Online = true
	device.Sharing = &state.Sharing
	device.Port = state.Port
	device.UDP = &state.UDP
	device.AccountDirect = &state.AccountDirect
	device.LAN = state.LAN
	device.Relay = state.Relay
	if state.IDConnect != nil {
		device.IDConnect = &wire.DirectoryIDConnect{Accept: state.IDConnect.Accept}
	}
}
