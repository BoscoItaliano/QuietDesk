package sessions

import (
	"context"
	"database/sql"
	"errors"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
)

func (s *Service) linkDeskAssist(ctx context.Context, tx *sql.Tx, actor auth.Actor, ticket string, digest [32]byte, now int64) (string, error) {
	settings, err := config.Read(ctx, tx)
	if err != nil {
		return "", err
	}
	if err := s.limitAssist(assistCaller{Actor: actor}, wire.AssistClaim, settings.Limits); err != nil {
		return "", err
	}
	if !settings.TemporaryAssist || !settings.IDConnect || !settings.PlatformRelay {
		return "", notAllowed
	}
	var id string
	err = tx.QueryRowContext(ctx, `UPDATE assist_invites SET helpdesk_ticket=?
		WHERE code_digest=? AND issued_by_guest=1 AND state='waiting' AND expires_at>? AND helpdesk_ticket=''
		AND (organization_id='' OR organization_id=(SELECT organization_id FROM helpdesk_tickets WHERE id=?))
		AND NOT EXISTS(SELECT 1 FROM helpdesk_attempts a JOIN assist_invites i ON i.id=a.invite
			WHERE a.ticket=? AND a.ended_at IS NULL AND i.expires_at>?)
		RETURNING id`, ticket, digest[:], now, ticket, ticket, now).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", notFound
	}
	if err != nil {
		return "", err
	}
	// Expire a stale predecessor before recording the successor.
	if err := s.revokeDeskAssist(ctx, tx, actor, ticket, "helpdesk_replaced", now); err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO helpdesk_attempts(invite,ticket,linked_at,state) VALUES(?,?,?,'waiting')`, id, ticket, now)
	return id, err
}

func (s *Service) revokeDeskAssist(ctx context.Context, tx *sql.Tx, actor auth.Actor, ticket, reason string, now int64) error {
	x, err := scanAssist(tx.QueryRowContext(ctx, `SELECT `+assistFields+` FROM assist_invites WHERE id=
		(SELECT invite FROM helpdesk_attempts WHERE ticket=? AND ended_at IS NULL)`, ticket))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if x.ExpiresAt <= now {
		return s.refreshAssist(ctx, tx, &x, now, true)
	}
	return s.transitionAssist(ctx, tx, assistCaller{Actor: actor}, &x, wire.AssistRevoked, reason, now)
}

func deskAssistAllowed(ctx context.Context, tx *sql.Tx, ticket, account string) (bool, error) {
	var permitted bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM helpdesk_tickets t
		JOIN organization_members m ON m.organization_id=t.organization_id AND m.account_id=t.technician
		JOIN organization_members r ON r.organization_id=t.organization_id AND r.account_id=t.requester
		JOIN accounts a ON a.id=t.requester AND a.status='active'
		WHERE t.id=? AND t.state='open' AND t.technician=?)`, ticket, account).Scan(&permitted)
	return permitted, err
}

func (s *Service) recordDeskAssist(ctx context.Context, tx *sql.Tx, x assistInvite, now int64) error {
	var booking string
	err := tx.QueryRowContext(ctx, `UPDATE helpdesk_attempts SET state=?,
		session_id=COALESCE((SELECT id FROM assist_sessions WHERE invite=?),session_id),
		active_at=CASE WHEN ? THEN COALESCE(active_at,?) ELSE active_at END,
		technician_account=CASE WHEN ? THEN ? ELSE technician_account END,
		booking=CASE WHEN ? AND active_at IS NULL THEN COALESCE((SELECT id FROM support_bookings
			WHERE ticket=helpdesk_attempts.ticket AND state='claimed' AND technician=? AND ends_at>?), '') ELSE booking END,
		ended_at=CASE WHEN ? THEN MIN(?,?) ELSE ended_at END WHERE invite=?
		RETURNING booking`,
		x.State, x.Invite, x.State == wire.AssistActive, now, x.State == wire.AssistActive, x.technician.AccountID,
		x.State == wire.AssistActive, x.technician.AccountID, now, !x.State.Live(), now, x.ExpiresAt, x.Invite).Scan(&booking)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil || x.State.Live() || booking == "" {
		return err
	}
	// Close only the claim that was already in effect when this session started.
	var id, org string
	err = tx.QueryRowContext(ctx, `UPDATE support_bookings SET
		state='released',ended_at=MIN(ends_at,?),revision=revision+1
		WHERE id=? AND state='claimed'
		RETURNING id,(SELECT organization_id FROM support_shifts WHERE support_shifts.id=support_bookings.shift)`,
		min(now, x.ExpiresAt), booking).Scan(&id, &org)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.auditBookingEnd(ctx, tx, org, id, "released")
}
