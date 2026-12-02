package audit

import (
	"context"
	"strconv"
	"time"

	"quietdesk/server/internal/store"
)

func (l Log) OrganizationOffline(ctx context.Context, db store.DBTX, device string, seen time.Time) error {
	// The device identity and last observation identify this online interval.
	ref := device + ":" + strconv.FormatInt(seen.UnixNano(), 10)
	_, err := db.ExecContext(ctx, `INSERT INTO audit (at, actor_kind, actor_id, action, target, ip, detail_json,
			account_id, organization_id, outcome, correlation_id, organization_resource)
		SELECT ?, 'system', 'presence', 'organization.device.offline', m.id, '', '{}',
			r.custodian_id, r.organization_id, 'offline', ?, m.id
		FROM managed_machines m JOIN organization_machines r ON r.machine_id=m.id
		WHERE m.device_uuid=? AND m.state='bound' AND NOT EXISTS (
			SELECT 1 FROM audit WHERE organization_id=r.organization_id AND correlation_id=? AND action='organization.device.offline')`,
		l.Clock.Now().Unix(), ref, device, ref)
	return err
}
