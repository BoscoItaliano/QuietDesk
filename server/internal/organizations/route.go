package organizations

import (
	"context"
	"database/sql"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/presence"
	"quietdesk/server/internal/store"
)

func (s *Service) Route(ctx context.Context, actor auth.Actor, ref wire.OrganizationDeviceReference) (wire.OrganizationRoute, error) {
	var route wire.OrganizationRoute
	if !wire.ValidUUID(ref.OrganizationID) || !wire.ValidUUID(ref.MachineID) {
		return route, invalid()
	}
	err := s.Presence.WithOnline(func(lookup presence.Lookup) error {
		return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
			if err := active(ctx, tx, actor); err != nil {
				return err
			}
			if _, _, err := s.desktopAccess(ctx, tx, actor, ref.OrganizationID, ref.MachineID); err != nil {
				return err
			}
			target, err := Machine(ctx, tx, ref.OrganizationID, ref.MachineID)
			if err != nil {
				return err
			}
			if target.DeviceUUID == actor.DeviceUUID {
				return denied()
			}

			if err := rejectUnsupportedManagedHost(ctx, tx, target.OrganizationID, target.DeviceUUID); err != nil {
				return err
			}
			var epoch int64
			var supportsGrant, supportsPolicy, supportsViewOnly bool
			err = tx.QueryRowContext(ctx, `SELECT nid,name,platform,presence_epoch,
				EXISTS(SELECT 1 FROM json_each(caps_json) WHERE value=?),
				EXISTS(SELECT 1 FROM json_each(caps_json) WHERE value=?),
				EXISTS(SELECT 1 FROM json_each(caps_json) WHERE value=?)
				FROM devices WHERE uuid=?`, wire.OrganizationHostCapability, wire.OrganizationPolicyCapability, wire.OrganizationViewOnlyCapability, target.DeviceUUID).
				Scan(&route.Device.NID, &route.Device.Name, &route.Platform, &epoch, &supportsGrant, &supportsPolicy, &supportsViewOnly)
			if err != nil {
				return err
			}
			policy, err := sessionPolicy(ctx, tx, target)
			if err != nil {
				return err
			}
			if !supportsGrant || !policy.SupportedBy(supportsPolicy, supportsViewOnly) {
				return policyUnsupported()
			}
			online, ok := lookup(target.CustodianID, target.DeviceUUID, epoch)
			if !ok || !online.Sharing || !online.AccountDirect || online.Port == 0 || len(online.LAN) == 0 {
				return auth.Reject(wire.CodeNoRoute, "团队设备未发布可用的局域网路由")
			}
			route.Device.UUID, route.Port, route.LAN = target.DeviceUUID, online.Port, online.LAN
			return nil
		})
	})
	return route, err
}
