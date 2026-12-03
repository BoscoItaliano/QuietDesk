package sessions

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
	_ "time/tzdata"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/organizations"
	"quietdesk/server/internal/store"
)

type BookingChange struct {
	Action, Mutation, ID, Machine, Shift, Ticket, Zone, Start, End string
	Revision, Capacity                                             int64
}

type bookingWindow struct {
	Start, End int64
}

const bookingTime = "2006-01-02T15:04:05-07:00"

func BookingLocation(zone string) (*time.Location, error) {
	if zone == "" || zone == "Local" || len(zone) > 100 {
		return nil, badRequest
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return nil, badRequest
	}
	return loc, nil
}

func parseBookingWindow(req BookingChange) (bookingWindow, error) {
	loc, err := BookingLocation(req.Zone)
	if err != nil {
		return bookingWindow{}, err
	}
	parse := func(value string) (time.Time, error) {
		t, err := time.Parse(bookingTime, value)
		if err != nil || t.In(loc).Format(bookingTime) != value {
			return time.Time{}, auth.Reject(wire.CodeBadRequest, "时间或偏移与班次时区不符，请核对夏令时")
		}
		return t, nil
	}
	start, err := parse(req.Start)
	if err != nil {
		return bookingWindow{}, err
	}
	end, err := parse(req.End)
	if err != nil {
		return bookingWindow{}, err
	}
	if !start.Before(end) {
		return bookingWindow{}, badRequest
	}
	return bookingWindow{Start: start.Unix(), End: end.Unix()}, nil
}

var bookingConflict = auth.Reject(wire.CodeOrganizationConflict, "时段、容量或记录状态已变化，请刷新后重试")

func (s *Service) ChangeBooking(ctx context.Context, actor auth.Actor, org string, req BookingChange) (string, error) {
	if !wire.ValidUUID(org) || !wire.ValidUUID(req.Mutation) {
		return "", badRequest
	}
	if req.Action != "add-shift" && req.Action != "book" && (!wire.ValidUUID(req.ID) || req.Revision < 1) {
		return "", badRequest
	}
	var window bookingWindow
	switch req.Action {
	case "add-shift", "edit-shift", "book", "reschedule":
		if (req.Action == "add-shift" && !wire.ValidUUID(req.Machine)) ||
			((req.Action == "add-shift" || req.Action == "edit-shift") && (req.Capacity < 1 || req.Capacity > 100)) ||
			((req.Action == "book" || req.Action == "reschedule") && !wire.ValidUUID(req.Shift)) ||
			(req.Action == "book" && !wire.ValidUUID(req.Ticket)) {
			return "", badRequest
		}
		var err error
		window, err = parseBookingWindow(req)
		if err != nil {
			return "", err
		}
	case "claim-seat", "release-seat", "cancel-booking":
	default:
		return "", badRequest
	}
	raw, err := json.Marshal(struct {
		Kind, Org string
		BookingChange
	}{"support-booking", org, req})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(raw)
	var id string
	err = store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		p, err := organizations.Principal(ctx, tx, org, actor.AccountID)
		if err != nil {
			return err
		}
		if req.Action != "claim-seat" && req.Action != "release-seat" && !p.Role.Manages() {
			return bookingDenied
		}
		var previous []byte
		err = tx.QueryRowContext(ctx, `SELECT request_hash,result_id FROM organization_receipts WHERE account_id=? AND mutation_id=?`,
			actor.AccountID, req.Mutation).Scan(&previous, &id)
		if err == nil {
			if !bytes.Equal(previous, digest[:]) {
				return bookingConflict
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		now := s.Clock.Now().Unix()
		if err := s.sweepBookings(ctx, tx, org, now); err != nil {
			return err
		}
		id = req.ID
		switch req.Action {
		case "add-shift", "edit-shift":
			id, err = writeSupportShift(ctx, tx, org, req, window, now)
		default:
			id, err = writeSupportBooking(ctx, tx, p, actor.AccountID, req, window, now)
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO organization_receipts(account_id,mutation_id,request_hash,result_id)
			VALUES(?,?,?,?)`, actor.AccountID, req.Mutation, digest[:], id); err != nil {
			return err
		}
		return (audit.Log{Clock: s.Clock}).Write(ctx, tx, audit.Entry{ActorKind: "account", ActorID: actor.AccountID,
			AccountID: actor.AccountID, IP: actor.IP, Action: "booking." + req.Action, Target: id, OrganizationID: org,
			OrganizationResource: id, Outcome: "ok", CorrelationID: req.Mutation})
	})
	return id, err
}

var bookingDenied = auth.Reject(wire.CodeNotAllowed, "没有权限执行此预约操作")

func writeSupportShift(ctx context.Context, tx *sql.Tx, org string, req BookingChange, w bookingWindow, now int64) (string, error) {
	id, machine := req.ID, req.Machine
	if req.Action == "edit-shift" {
		var revision int64
		err := tx.QueryRowContext(ctx, `SELECT machine,revision FROM support_shifts WHERE organization_id=? AND id=?`, org, id).Scan(&machine, &revision)
		if err != nil {
			return "", bookingLookup(err)
		}
		if req.Revision != revision {
			return "", bookingConflict
		}
	} else {
		var err error
		id, err = auth.NewUUID()
		if err != nil {
			return "", err
		}
	}
	if w.End <= now {
		return "", bookingConflict
	}
	var eligible, overlaps, outside bool
	err := tx.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM organization_machines WHERE organization_id=? AND machine_id=?),
		EXISTS(SELECT 1 FROM support_shifts WHERE organization_id=? AND machine=? AND id<>?
			AND starts_at<? AND ends_at>?),
		EXISTS(SELECT 1 FROM support_bookings WHERE shift=? AND ended_at IS NULL AND (starts_at<? OR ends_at>?))`,
		org, machine, org, machine, id, w.End, w.Start, id, w.Start, w.End).Scan(&eligible, &overlaps, &outside)
	if err != nil {
		return "", err
	}
	if !eligible {
		return "", notFound
	}
	if overlaps || outside {
		return "", bookingConflict
	}
	if req.Action == "add-shift" {
		_, err = tx.ExecContext(ctx, `INSERT INTO support_shifts(id,organization_id,machine,starts_at,ends_at,zone,capacity)
			VALUES(?,?,?,?,?,?,?)`, id, org, machine, w.Start, w.End, req.Zone, req.Capacity)
	} else {
		if err := checkCapacity(ctx, tx, id, w, req.Capacity); err != nil {
			return "", err
		}
		_, err = tx.ExecContext(ctx, `UPDATE support_shifts SET starts_at=?,ends_at=?,zone=?,capacity=?,revision=revision+1 WHERE id=?`,
			w.Start, w.End, req.Zone, req.Capacity, id)
	}
	return id, err
}

func bookingLookup(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return notFound
	}
	return err
}

// Group boundary deltas before the running sum so adjoining reservations share a seat.
func checkCapacity(ctx context.Context, tx *sql.Tx, shift string, w bookingWindow, limit int64) error {
	var peak int64
	err := tx.QueryRowContext(ctx, `WITH occupied AS (
		SELECT MAX(starts_at,?) AS start, MIN(ends_at,?) AS end FROM support_bookings
		WHERE shift=? AND ended_at IS NULL AND starts_at<? AND ends_at>?
	), boundaries AS (
		SELECT start AS at,1 AS change FROM occupied UNION ALL SELECT end,-1 FROM occupied
	), counts AS (
		SELECT SUM(SUM(change)) OVER (ORDER BY at) AS seats FROM boundaries GROUP BY at
	) SELECT COALESCE(MAX(seats),0) FROM counts`, w.Start, w.End, shift, w.End, w.Start).Scan(&peak)
	if err == nil && peak > limit {
		return bookingConflict
	}
	return err
}

func writeSupportBooking(ctx context.Context, tx *sql.Tx, org wire.Organization, account string, req BookingChange, w bookingWindow, now int64) (string, error) {
	ticket := req.Ticket
	if req.Action != "book" {
		var tech, state, assignee string
		var revision, start, end int64
		err := tx.QueryRowContext(ctx, `SELECT b.ticket,b.technician,b.state,b.revision,b.starts_at,b.ends_at,t.technician
			FROM support_bookings b JOIN support_shifts s ON s.id=b.shift JOIN helpdesk_tickets t ON t.id=b.ticket
			WHERE b.id=? AND s.organization_id=?`, req.ID, org.ID).Scan(&ticket, &tech, &state, &revision, &start, &end, &assignee)
		if err != nil {
			return "", bookingLookup(err)
		}
		if req.Revision != revision || (state != "waiting" && state != "claimed") || end <= now {
			return "", bookingConflict
		}
		switch req.Action {
		case "claim-seat":
			if assignee != "" && assignee != account {
				return "", bookingDenied
			}
			if state != "waiting" || start > now {
				return "", bookingConflict
			}
			var busy bool
			err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM support_bookings b JOIN support_shifts s ON s.id=b.shift
				WHERE s.organization_id=? AND b.technician=? AND b.state='claimed' AND b.ends_at>?)`, org.ID, account, now).Scan(&busy)
			if err != nil {
				return "", err
			}
			if busy {
				return "", bookingConflict
			}
			_, err = tx.ExecContext(ctx, `UPDATE support_bookings SET state='claimed',technician=?,claimed_at=?,revision=revision+1 WHERE id=?`, account, now, req.ID)
			return req.ID, err
		case "release-seat":
			if tech != account && !org.Role.Manages() {
				return "", bookingDenied
			}
			if state != "claimed" {
				return "", bookingConflict
			}
			return req.ID, endSupportBooking(ctx, tx, req.ID, "released", now)
		case "cancel-booking":
			return req.ID, endSupportBooking(ctx, tx, req.ID, "cancelled", now)
		case "reschedule":
			if err := endSupportBooking(ctx, tx, req.ID, "rescheduled", now); err != nil {
				return "", err
			}
		}
	}

	var bounds bookingWindow
	var capacity int64
	var zone string
	err := tx.QueryRowContext(ctx, `SELECT s.starts_at,s.ends_at,s.capacity,s.zone FROM support_shifts s
		JOIN organization_machines m ON m.organization_id=s.organization_id AND m.machine_id=s.machine
		JOIN helpdesk_tickets t ON t.organization_id=s.organization_id AND t.id=? AND t.state='open'
		WHERE s.id=? AND s.organization_id=?`, ticket, req.Shift, org.ID).Scan(&bounds.Start, &bounds.End, &capacity, &zone)
	if err != nil {
		return "", bookingLookup(err)
	}
	if req.Zone != zone || w.Start < bounds.Start || w.End > bounds.End || w.End <= now {
		return "", bookingConflict
	}
	var existing bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM support_bookings WHERE ticket=? AND ended_at IS NULL)`, ticket).Scan(&existing); err != nil {
		return "", err
	}
	if existing {
		return "", bookingConflict
	}
	if err := checkCapacity(ctx, tx, req.Shift, w, capacity-1); err != nil {
		return "", err
	}
	id, err := auth.NewUUID()
	if err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO support_bookings(id,shift,ticket,starts_at,ends_at) VALUES(?,?,?,?,?)`, id, req.Shift, ticket, w.Start, w.End)
	return id, err
}

func endSupportBooking(ctx context.Context, tx *sql.Tx, id, state string, now int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE support_bookings SET state=?,ended_at=MIN(ends_at,?),revision=revision+1 WHERE id=?`, state, now, id)
	return err
}

func (s *Service) sweepBookings(ctx context.Context, tx *sql.Tx, org string, now int64) error {
	rows, err := tx.QueryContext(ctx, `UPDATE support_bookings AS b SET state=CASE WHEN ends_at<=? THEN 'expired' ELSE 'cancelled' END,
		ended_at=MIN(ends_at,?),revision=revision+1 WHERE ended_at IS NULL AND EXISTS (
		SELECT 1 FROM support_shifts s JOIN helpdesk_tickets t ON t.id=b.ticket
		WHERE s.id=b.shift AND (?='' OR s.organization_id=?) AND (b.ends_at<=? OR t.state<>'open'
			OR NOT EXISTS(SELECT 1 FROM organization_machines m WHERE m.organization_id=s.organization_id AND m.machine_id=s.machine)
			OR (b.state='claimed' AND (t.technician NOT IN ('',b.technician) OR NOT EXISTS(
				SELECT 1 FROM organization_members m JOIN accounts a ON a.id=m.account_id AND a.status='active'
				WHERE m.organization_id=s.organization_id AND m.account_id=b.technician)))))
		RETURNING id,shift,state`, now, now, org, org, now)
	if err != nil {
		return err
	}
	type ended struct{ id, shift, state string }
	var items []ended
	for rows.Next() {
		var item ended
		if err := rows.Scan(&item.id, &item.shift, &item.state); err != nil {
			rows.Close()
			return err
		}
		items = append(items, item)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, item := range items {
		var tenant string
		if err := tx.QueryRowContext(ctx, `SELECT organization_id FROM support_shifts WHERE id=?`, item.shift).Scan(&tenant); err != nil {
			return err
		}
		if err := s.auditBookingEnd(ctx, tx, tenant, item.id, item.state); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) auditBookingEnd(ctx context.Context, tx *sql.Tx, org, id, state string) error {
	return (audit.Log{Clock: s.Clock}).Write(ctx, tx, audit.Entry{ActorKind: "service", Action: "booking." + state,
		OrganizationID: org, OrganizationResource: id, Target: id, Outcome: "ok", CorrelationID: id + ":" + state})
}
