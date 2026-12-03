package sessions

import (
	"context"
	"database/sql"
	"errors"

	"quietdesk/account/wire"
	"quietdesk/server/internal/organizations"
	"quietdesk/server/internal/presence"
)

type SupportShift struct {
	ID, Machine, Name, Zone        string
	Start, End, Capacity, Revision int64
}

type SupportBooking struct {
	ID, Shift, Ticket, Subject, State, Technician, Assignee, Name, Zone string
	Start, End, Revision                                                int64
	CanClaim, CanRelease                                                bool
}

type BookingUsage struct {
	Name    string
	Seconds int64
}

type SupportMachine struct {
	ID, Name, Group string
}

type BookingPage struct {
	Organization wire.Organization
	Machines     []SupportMachine
	Shifts       []SupportShift
	Bookings     []SupportBooking
	Work, Seats  []BookingUsage
	Online       int
}

func (s *Service) ReadBookings(ctx context.Context, org, account string, from, until int64) (BookingPage, error) {
	var page BookingPage
	if !wire.ValidUUID(org) || from >= until {
		return page, badRequest
	}
	err := s.Presence.WithOnline(func(lookup presence.Lookup) error {
		tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer tx.Rollback()
		page.Organization, err = organizations.Principal(ctx, tx, org, account)
		if err != nil {
			return err
		}
		now := s.Clock.Now().Unix()
		if err := page.readSchedule(ctx, tx, account, from, until, now); err != nil || !page.Organization.Role.Manages() {
			return err
		}
		if err := page.readMachines(ctx, tx); err != nil {
			return err
		}
		if err := page.readUsage(ctx, tx, from, until, now); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT d.account_id,d.uuid,d.presence_epoch FROM organization_members m
			JOIN accounts a ON a.id=m.account_id AND a.status='active'
			JOIN devices d ON d.account_id=m.account_id AND d.status='active' WHERE m.organization_id=?`, org)
		if err != nil {
			return err
		}
		defer rows.Close()
		online := map[string]bool{}
		for rows.Next() {
			var id, device string
			var epoch int64
			if err := rows.Scan(&id, &device, &epoch); err != nil {
				return err
			}
			if _, ok := lookup(id, device, epoch); ok {
				online[id] = true
			}
		}
		page.Online = len(online)
		return rows.Err()
	})
	return page, err
}

func (p *BookingPage) readMachines(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT m.machine_id,d.name,COALESCE(g.name,'')
		FROM organization_machines m JOIN managed_machines mm ON mm.id=m.machine_id
		JOIN devices d ON d.uuid=mm.device_uuid LEFT JOIN organization_groups g
			ON g.organization_id=m.organization_id AND g.id=m.group_id
		WHERE m.organization_id=? ORDER BY g.name,d.name,m.machine_id`, p.Organization.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var item SupportMachine
		if err := rows.Scan(&item.ID, &item.Name, &item.Group); err != nil {
			return err
		}
		p.Machines = append(p.Machines, item)
	}
	return rows.Err()
}

func (p *BookingPage) readSchedule(ctx context.Context, tx *sql.Tx, account string, from, until, now int64) error {
	org, manager := p.Organization.ID, p.Organization.Role.Manages()
	rows, err := tx.QueryContext(ctx, `SELECT s.id,s.machine,d.name,s.zone,s.starts_at,s.ends_at,s.capacity,s.revision
		FROM support_shifts s JOIN organization_machines m ON m.organization_id=s.organization_id AND m.machine_id=s.machine
		JOIN managed_machines mm ON mm.id=m.machine_id JOIN devices d ON d.uuid=mm.device_uuid
		WHERE s.organization_id=? AND s.starts_at<? AND s.ends_at>? ORDER BY s.starts_at,s.id`, org, until, from)
	if err != nil {
		return err
	}
	for rows.Next() {
		var entry SupportShift
		if err := rows.Scan(&entry.ID, &entry.Machine, &entry.Name, &entry.Zone, &entry.Start, &entry.End, &entry.Capacity, &entry.Revision); err != nil {
			rows.Close()
			return err
		}
		p.Shifts = append(p.Shifts, entry)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	rows, err = tx.QueryContext(ctx, `SELECT b.id,s.id,t.id,t.subject,
		CASE WHEN b.ended_at IS NOT NULL THEN b.state WHEN b.ends_at<=? THEN 'expired'
			WHEN t.state<>'open' OR m.machine_id IS NULL THEN 'cancelled' ELSE b.state END,
		b.technician,t.technician,COALESCE(d.name,s.machine),s.zone,b.starts_at,b.ends_at,b.revision
		FROM support_bookings b JOIN support_shifts s ON s.id=b.shift
		JOIN helpdesk_tickets t ON t.id=b.ticket
		LEFT JOIN organization_machines m ON m.organization_id=s.organization_id AND m.machine_id=s.machine
		LEFT JOIN managed_machines mm ON mm.id=m.machine_id LEFT JOIN devices d ON d.uuid=mm.device_uuid
		WHERE s.organization_id=? AND b.starts_at<? AND b.ends_at>?
		AND (? OR t.requester=? OR t.technician=? OR b.technician=? OR (b.state='waiting' AND t.technician='' AND t.state='open' AND b.ends_at>?))
		ORDER BY b.starts_at,b.id`, now, org, until, from, manager, account, account, account, now)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var entry SupportBooking
		if err := rows.Scan(&entry.ID, &entry.Shift, &entry.Ticket, &entry.Subject, &entry.State, &entry.Technician,
			&entry.Assignee, &entry.Name, &entry.Zone, &entry.Start, &entry.End, &entry.Revision); err != nil {
			return err
		}
		entry.CanClaim = entry.State == "waiting" && entry.Start <= now && (entry.Assignee == "" || entry.Assignee == account)
		entry.CanRelease = entry.State == "claimed" && (manager || entry.Technician == account)
		p.Bookings = append(p.Bookings, entry)
	}
	return rows.Err()
}

func (p *BookingPage) readUsage(ctx context.Context, tx *sql.Tx, from, until, now int64) error {
	// Each confirmed helpdesk session contributes its observed active interval.
	// Expired live attempts are capped even before the session sweep records the end.
	work, err := bookingUsageRows(ctx, tx, `SELECT COALESCE(NULLIF(a.display_name,''),a.username,'已删除账号'),
		SUM(MAX(0, MIN(?,COALESCE(h.ended_at,MIN(?,i.expires_at),?))-MAX(?,h.active_at))) AS seconds
		FROM helpdesk_attempts h JOIN helpdesk_tickets t ON t.id=h.ticket
		LEFT JOIN assist_invites i ON i.id=h.invite LEFT JOIN accounts a ON a.id=h.technician_account
		WHERE t.organization_id=? AND h.active_at<? AND h.technician_account<>''
		GROUP BY h.technician_account HAVING seconds>0 ORDER BY seconds DESC,h.technician_account`,
		until, now, now, from, p.Organization.ID, until)
	if err != nil {
		return err
	}
	p.Work = work
	p.Seats, err = bookingUsageRows(ctx, tx, `SELECT COALESCE(d.name,s.machine),
		SUM(MAX(0,MIN(?,b.ends_at,COALESCE(b.ended_at,?))-MAX(?,b.claimed_at))) AS seconds
		FROM support_bookings b JOIN support_shifts s ON s.id=b.shift
		LEFT JOIN organization_machines m ON m.organization_id=s.organization_id AND m.machine_id=s.machine
		LEFT JOIN managed_machines mm ON mm.id=m.machine_id LEFT JOIN devices d ON d.uuid=mm.device_uuid
		WHERE s.organization_id=? AND b.claimed_at<? AND b.ends_at>?
		GROUP BY s.machine HAVING seconds>0 ORDER BY seconds DESC,s.machine`,
		until, now, from, p.Organization.ID, until, from)
	return err
}

func bookingUsageRows(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]BookingUsage, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BookingUsage
	for rows.Next() {
		var entry BookingUsage
		if err := rows.Scan(&entry.Name, &entry.Seconds); err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}
