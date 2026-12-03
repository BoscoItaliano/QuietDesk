package sessions

import (
	"context"
	"database/sql"
	"errors"

	"quietdesk/account/wire"
	"quietdesk/server/internal/organizations"
)

type DeskAttempt struct {
	Invite, State, Session string
	Linked, Active, Ended  int64
}

type DeskRow struct {
	DeskTicket
	TechnicianName string
	ServiceSeconds int64
	Overdue        bool
}

type DeskPage struct {
	Organization   wire.Organization
	Rows           []DeskRow
	Attempts       []DeskAttempt
	ArchiveSources []int64
	Next           string
}

const deskDuration = `COALESCE((SELECT SUM(MAX(0,COALESCE(ended_at,MIN(?,i.expires_at),?)-active_at))
	FROM helpdesk_attempts a LEFT JOIN assist_invites i ON i.id=a.invite WHERE a.ticket=helpdesk_tickets.id),0)`

func (s *Service) ReadDesk(ctx context.Context, org, account, id, after string, from, until int64) (DeskPage, error) {
	var page DeskPage
	if !wire.ValidUUID(org) || (id != "" && !wire.ValidUUID(id)) || (after != "" && !wire.ValidUUID(after)) {
		return page, badRequest
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	page.Organization, err = organizations.Principal(ctx, tx, org, account)
	if err != nil {
		return page, err
	}
	now := s.Clock.Now().Unix()
	rows, err := tx.QueryContext(ctx, `SELECT `+deskFields+`,
		COALESCE((SELECT display_name FROM accounts WHERE accounts.id=technician),''),
		`+deskDuration+` FROM helpdesk_tickets
		WHERE organization_id=? AND `+deskVisible+` AND (?='' OR id=?)
		AND (?=0 OR (created_at>=? AND created_at<?))
		AND (?='' OR (created_at,id)<(SELECT created_at,id FROM helpdesk_tickets WHERE organization_id=?
			AND id=? AND `+deskVisible+`))
		ORDER BY created_at DESC,id DESC LIMIT 51`, now, now, org, page.Organization.Role.Manages(), account, account,
		id, id, until, from, until, after, org, after, page.Organization.Role.Manages(), account, account)
	if err != nil {
		return page, err
	}
	for rows.Next() {
		var row DeskRow
		err = rows.Scan(&row.ID, &row.Subject, &row.Requester, &row.Technician, &row.State, &row.Notice, &row.Revision,
			&row.Created, &row.Due, &row.Closed, &row.Rating, &row.TechnicianName, &row.ServiceSeconds)
		if err != nil {
			rows.Close()
			return page, err
		}
		end := row.Closed
		if row.State == "open" {
			end = now
		}
		row.Overdue = end > row.Due
		page.Rows = append(page.Rows, row)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return page, err
	}
	if len(page.Rows) > 50 {
		page.Rows = page.Rows[:50]
		page.Next = page.Rows[49].ID
	}
	if id == "" {
		return page, nil
	}
	if len(page.Rows) == 0 {
		return page, notFound
	}
	if page.Organization.Role.Manages() {
		archives, err := tx.QueryContext(ctx, `SELECT source_id FROM organization_event_archive
			WHERE ticket=? AND organization_id=? AND expires_at>? ORDER BY source_id DESC`, id, org, now)
		if err != nil {
			return page, err
		}
		for archives.Next() {
			var source int64
			if err := archives.Scan(&source); err != nil {
				archives.Close()
				return page, err
			}
			page.ArchiveSources = append(page.ArchiveSources, source)
		}
		if err := errors.Join(archives.Err(), archives.Close()); err != nil {
			return page, err
		}
	}
	ticket := page.Rows[0]
	if !page.Organization.Role.Manages() && ticket.Requester != account && ticket.Technician != account {
		return page, nil
	}
	rows, err = tx.QueryContext(ctx, `SELECT a.invite,CASE WHEN a.ended_at IS NULL AND i.expires_at<=? THEN 'expired' ELSE a.state END,
		a.session_id,a.linked_at,COALESCE(a.active_at,0),COALESCE(a.ended_at,0)
		FROM helpdesk_attempts a LEFT JOIN assist_invites i ON i.id=a.invite
		WHERE a.ticket=? ORDER BY a.linked_at DESC,a.rowid DESC LIMIT 50`, now, id)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var a DeskAttempt
		if err := rows.Scan(&a.Invite, &a.State, &a.Session, &a.Linked, &a.Active, &a.Ended); err != nil {
			return page, err
		}
		page.Attempts = append(page.Attempts, a)
	}
	return page, rows.Err()
}
