package lines

import (
	"context"
	"database/sql"
	"errors"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

// A reporting device chooses a new boot ID on each tsnet restart.
const maxDERPBootsPerDeviceNodeDay = 256

func (s *Service) RecordDERPUsage(ctx context.Context, actor auth.Actor, line string, req wire.PublicDERPUsageRequest) error {
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		today := s.clock.Now().Unix() / 86400
		if !wire.IsPlatformLineID(line) || !wire.ValidDeviceUUID(req.Boot) || req.Day > today ||
			req.Day <= today-wire.PublicDERPUsageDays || req.Bytes < 0 || req.Bytes > 1<<50 || req.Direct < 0 || req.Direct > 1<<50 || req.ControlURL == "" {
			return auth.Reject(wire.CodeBadRequest, "公共节点用量数据无效")
		}
		if err := auth.RequireActive(ctx, tx, actor); err != nil {
			return err
		}
		var node string
		err := tx.QueryRowContext(ctx, `SELECT n.hs_instance_id FROM device_nodes n
			JOIN hs_instances h ON h.id=n.hs_instance_id
			WHERE n.account_id=? AND n.device_uuid=? AND n.line_id=? AND n.verified=1 AND h.control_url=?`,
			actor.AccountID, actor.DeviceUUID, line, req.ControlURL).Scan(&node)
		if errors.Is(err, sql.ErrNoRows) {
			return auth.Reject(wire.CodeNotAllowed, "设备尚未验证此公共节点")
		}
		if err != nil {
			return err
		}
		var previous, previousDirect int64
		err = tx.QueryRowContext(ctx, `SELECT bytes,direct FROM public_derp_usage_series
			WHERE account=? AND device=? AND node=? AND boot=? AND day=?`,
			actor.AccountID, actor.DeviceUUID, node, req.Boot, req.Day).Scan(&previous, &previousDirect)
		// Each counter only grows within a boot and day; a client that omits direct keeps the stored value.
		req.Bytes, req.Direct = max(req.Bytes, previous), max(req.Direct, previousDirect)
		if err == nil && req.Bytes == previous && req.Direct == previousDirect {
			return nil
		}
		if errors.Is(err, sql.ErrNoRows) {
			var boots int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM public_derp_usage_series
				WHERE account=? AND device=? AND node=? AND day=?`,
				actor.AccountID, actor.DeviceUUID, node, req.Day).Scan(&boots); err != nil {
				return err
			}
			if boots >= maxDERPBootsPerDeviceNodeDay {
				return auth.Reject(wire.CodeBadRequest, "设备当日在此节点的用量序列过多")
			}
		} else if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO public_derp_usage_series(account,device,node,boot,day,bytes,direct) VALUES(?,?,?,?,?,?,?)
			ON CONFLICT(account,device,node,day,boot) DO UPDATE SET bytes=excluded.bytes,direct=excluded.direct`,
			actor.AccountID, actor.DeviceUUID, node, req.Boot, req.Day, req.Bytes, req.Direct); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO public_derp_usage_daily(day,node,account,bytes,direct) VALUES(?,?,?,?,?)
			ON CONFLICT(day,node,account) DO UPDATE SET bytes=bytes+min(excluded.bytes,9223372036854775807-bytes),
				direct=direct+min(excluded.direct,9223372036854775807-direct)`,
			req.Day, node, actor.AccountID, req.Bytes-previous, req.Direct-previousDirect)
		return err
	})
}
