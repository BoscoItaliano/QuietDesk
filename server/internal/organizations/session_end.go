package organizations

import (
	"context"
	"database/sql"
	"errors"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

func (s *Service) ReportGrantEnd(ctx context.Context, actor auth.Actor, req wire.OrganizationGrantEnd) (wire.EmptyRequest, error) {
	var reply wire.EmptyRequest
	if !wire.ValidUUID(req.ID) {
		return reply, invalid()
	}
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := auth.RequireActive(ctx, tx, actor); err != nil {
			return err
		}
		var org, machine string
		var reported bool
		err := tx.QueryRowContext(ctx, `SELECT organization_id,organization_resource,EXISTS(
			SELECT 1 FROM audit WHERE action='organization.session.ended' AND correlation_id=?1)
			FROM audit WHERE correlation_id=?1 AND action='organization.grant.claimed' AND actor_id=?2
				AND account_id=?3 AND organization_id IS NOT NULL`,
			req.ID, actor.DeviceUUID, actor.AccountID).Scan(&org, &machine, &reported)
		if errors.Is(err, sql.ErrNoRows) {
			return grantDenied()
		}
		if err != nil || reported {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM settings WHERE key=?", idleLockPrefix+req.ID); err != nil {
			return err
		}
		return s.Audit.Write(ctx, tx, audit.Entry{ActorKind: "device", ActorID: actor.DeviceUUID, AccountID: actor.AccountID,
			Action: "organization.session.ended", Target: machine, OrganizationID: org, OrganizationResource: machine,
			CorrelationID: req.ID, Outcome: "host_reported_closed"})
	})
	return reply, err
}
