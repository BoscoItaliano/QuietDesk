package sessions

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/organizations"
	"quietdesk/server/internal/store"
)

type DeskChange struct {
	Action, Mutation, ID, Subject, Technician, Code string
	Revision                                        int64
	SLAMinutes, Rating                              int64
}

type DeskTicket struct {
	ID, Subject, Requester, Technician, State, Notice string
	Revision, Created, Due, Closed, Rating            int64
}

const deskFields = `id,subject,requester,technician,state,notice,revision,created_at,due_at,
	COALESCE(closed_at,0),COALESCE(rating,0)`

func scanDesk(row scanner) (DeskTicket, error) {
	var t DeskTicket
	err := row.Scan(&t.ID, &t.Subject, &t.Requester, &t.Technician, &t.State, &t.Notice,
		&t.Revision, &t.Created, &t.Due, &t.Closed, &t.Rating)
	if errors.Is(err, sql.ErrNoRows) {
		err = notFound
	}
	return t, err
}

var deskConflict = auth.Reject(wire.CodeOrganizationConflict, "工单状态已变化，请刷新后重试")

func (s *Service) ChangeDesk(ctx context.Context, actor auth.Actor, org string, req DeskChange) (id string, err error) {
	if !wire.ValidUUID(org) || !wire.ValidUUID(req.Mutation) {
		return "", badRequest
	}
	req.Subject = strings.TrimSpace(req.Subject)
	var digest [sha256.Size]byte
	switch req.Action {
	case "create":
		if req.ID != "" || req.Subject == "" || !utf8.ValidString(req.Subject) ||
			utf8.RuneCountInString(req.Subject) > 120 || strings.ContainsFunc(req.Subject, unicode.IsControl) ||
			req.SLAMinutes < 1 || req.SLAMinutes > 30*24*60 {
			return "", badRequest
		}
	case "link":
		code, err := wire.NormalizeSecret(wire.SecretAssist, req.Code)
		if err != nil {
			return "", badRequest
		}
		digest = sha256.Sum256([]byte(code))
		req.Code = code
	case "transfer":
		req.Technician = strings.TrimSpace(req.Technician)
		if req.Technician == "" || len(req.Technician) > 128 {
			return "", badRequest
		}
	case "rate":
		if req.Rating < 1 || req.Rating > 5 {
			return "", badRequest
		}
	case "claim", "close", "cancel", "reopen":
	default:
		return "", badRequest
	}
	if req.Action != "create" && (!wire.ValidUUID(req.ID) || req.Revision < 1) {
		return "", badRequest
	}
	payload, err := json.Marshal(struct {
		DeskOrganization string
		DeskChange
	}{org, req})
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(payload)
	err = store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		p, err := organizations.Principal(ctx, tx, org, actor.AccountID)
		if err != nil {
			return err
		}
		var previous []byte
		err = tx.QueryRowContext(ctx, `SELECT request_hash,result_id FROM organization_receipts
			WHERE account_id=? AND mutation_id=?`, actor.AccountID, req.Mutation).Scan(&previous, &id)
		if err == nil {
			if !bytes.Equal(previous, hash[:]) {
				return deskConflict
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		now := s.Clock.Now().Unix()
		id = req.ID
		detail := map[string]any{}
		if req.Action == "create" {
			id, err = auth.NewUUID()
			if err != nil {
				return err
			}
			sla := req.SLAMinutes * 60
			_, err = tx.ExecContext(ctx, `INSERT INTO helpdesk_tickets(id,organization_id,requester,subject,created_at,sla_seconds,due_at)
				VALUES(?,?,?,?,?,?,?)`, id, org, actor.AccountID, req.Subject, now, sla, now+sla)
		} else {
			t, loadErr := scanDesk(tx.QueryRowContext(ctx, `SELECT `+deskFields+` FROM helpdesk_tickets
				WHERE organization_id=? AND id=? AND `+deskVisible, org, id, p.Role.Manages(), actor.AccountID, actor.AccountID))
			if loadErr != nil {
				return loadErr
			}
			if t.Revision != req.Revision {
				return deskConflict
			}
			err = s.updateDesk(ctx, tx, actor, p, t, req, digest, now, detail)
			if err == nil && (req.Action == "close" || req.Action == "cancel" || req.Action == "transfer") {
				err = s.sweepBookings(ctx, tx, org, now)
			}
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO organization_receipts(account_id,mutation_id,request_hash,result_id)
			VALUES(?,?,?,?)`, actor.AccountID, req.Mutation, hash[:], id); err != nil {
			return err
		}
		return (audit.Log{Clock: s.Clock}).Write(ctx, tx, audit.Entry{ActorKind: "account", ActorID: actor.AccountID,
			AccountID: actor.AccountID, IP: actor.IP, Action: "helpdesk." + req.Action, Target: id,
			OrganizationID: org, OrganizationResource: id, Outcome: "ok", CorrelationID: req.Mutation, Detail: detail})
	})
	return id, err
}

const deskVisible = `(? OR requester=? OR technician=? OR (technician='' AND state='open'))`

func (s *Service) updateDesk(ctx context.Context, tx *sql.Tx, actor auth.Actor, p wire.Organization,
	t DeskTicket, req DeskChange, digest [sha256.Size]byte, now int64, detail map[string]any) error {
	requester, technician, manager := t.Requester == actor.AccountID, t.Technician == actor.AccountID, p.Role.Manages()
	reason := ""
	switch req.Action {
	case "link":
		if !requester || t.State != "open" {
			return notAllowed
		}
		invite, err := s.linkDeskAssist(ctx, tx, actor, t.ID, digest, now)
		if err != nil {
			return err
		}
		t.Notice = ""
		detail["invite"] = invite
	case "claim":
		if t.State != "open" || t.Technician != "" {
			return deskConflict
		}
		t.Technician = actor.AccountID
		detail["technician"] = t.Technician
	case "transfer":
		if !manager && !technician {
			return notAllowed
		}
		if t.State != "open" {
			return deskConflict
		}
		var target string
		err := tx.QueryRowContext(ctx, `SELECT a.id FROM organization_members m
			JOIN accounts a ON a.id=m.account_id AND a.status='active'
			WHERE m.organization_id=? AND a.username=?`, p.ID, req.Technician).Scan(&target)
		if errors.Is(err, sql.ErrNoRows) {
			return notFound
		}
		if err != nil {
			return err
		}
		if t.Technician == target {
			return deskConflict
		}
		if t.Technician != "" {
			reason, t.Notice = "helpdesk_transferred", "transferred"
		}
		detail["previousTechnician"], detail["technician"] = t.Technician, target
		t.Technician = target
	case "close", "cancel":
		if !(manager || requester || (req.Action == "close" && technician)) {
			return notAllowed
		}
		if t.State != "open" {
			return deskConflict
		}
		t.State, reason, t.Closed = "closed", "helpdesk_closed", now
		if req.Action == "cancel" {
			t.State, reason = "cancelled", "helpdesk_cancelled"
		}
	case "reopen":
		if !manager && !requester {
			return notAllowed
		}
		if t.State == "open" {
			return deskConflict
		}
		// Each reopened cycle gets a new resolution deadline. Session history is retained.
		_, err := tx.ExecContext(ctx, `UPDATE helpdesk_tickets SET state='open',technician='',closed_at=NULL,
			rating=NULL,notice='',revision=revision+1,due_at=?+sla_seconds WHERE id=?`, now, t.ID)
		return err
	case "rate":
		if !requester || t.State != "closed" || t.Rating != 0 {
			return notAllowed
		}
		t.Rating = req.Rating
		detail["rating"] = t.Rating
	}
	if reason != "" {
		if err := s.revokeDeskAssist(ctx, tx, actor, t.ID, reason, now); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE helpdesk_tickets SET state=?,technician=?,revision=revision+1,
		closed_at=NULLIF(?,0),rating=NULLIF(?,0),notice=? WHERE id=?`, t.State, t.Technician, t.Closed, t.Rating, t.Notice, t.ID)
	return err
}
