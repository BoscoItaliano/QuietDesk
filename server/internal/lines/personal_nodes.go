package lines

import (
	"context"
	"database/sql"
	"net/netip"
	"strings"
	"unicode"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/events"
	"quietdesk/server/internal/store"
)

func (s *Service) ReportPersonalNode(ctx context.Context, actor auth.Actor, id string, request wire.LineNodeRequest) (wire.LineNodeResponse, error) {
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		line, err := s.loadUsablePersonal(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		ip, err := netip.ParseAddr(request.IP)
		if err != nil || ip.Zone() != "" || !ip.Unmap().IsGlobalUnicast() ||
			len(request.Hostname) > 253 || strings.ContainsFunc(request.Hostname, unicode.IsControl) {
			return auth.Reject(wire.CodeBadRequest, "节点地址或主机名无效")
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO device_nodes
			(device_uuid,line_id,account_id,hs_instance_id,ip,hostname,hs_node_id,verified,updated_at)
			VALUES(?,?,?,NULL,?,?,NULL,0,?)
			ON CONFLICT(device_uuid,line_id) DO UPDATE SET account_id=excluded.account_id,ip=excluded.ip,
				hostname=excluded.hostname,hs_instance_id=NULL,hs_node_id=NULL,verified=0,updated_at=excluded.updated_at
				WHERE device_nodes.account_id IS NOT excluded.account_id OR device_nodes.ip<>excluded.ip
					OR device_nodes.hostname<>excluded.hostname OR device_nodes.verified<>0
					OR device_nodes.hs_instance_id IS NOT NULL OR device_nodes.hs_node_id IS NOT NULL`,
			actor.DeviceUUID, line.ID, actor.AccountID, ip.Unmap().String(), request.Hostname, s.clock.Now().Unix())
		if err != nil {
			return err
		}
		changed, err := result.RowsAffected()
		if err != nil || changed == 0 || s.events == nil {
			return err
		}
		return s.events.Publish(ctx, tx, events.Notification{AccountID: actor.AccountID, Type: wire.EventDirectoryChanged})
	})
	return wire.LineNodeResponse{OK: err == nil}, err
}
