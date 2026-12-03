package sessions

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/store"
)

const sessionNoteLifetime = 7 * 24 * time.Hour

func (s *Service) SessionNotes(ctx context.Context, actor auth.Actor, req wire.SessionNotesRequest) (reply wire.SessionNotesResponse, err error) {
	req.Body = strings.TrimSpace(req.Body)
	if req.Action == "list" {
		if req.Session != "" || req.Body != "" {
			return reply, badRequest
		}
	} else if !wire.ValidSessionID(req.Session) || (req.Action == "send") != (req.Body != "") ||
		len(req.Body) > 2048 || !utf8.ValidString(req.Body) || strings.IndexByte(req.Body, 0) >= 0 {
		return reply, badRequest
	}
	err = store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := auth.RequireActive(ctx, tx, actor); err != nil {
			return err
		}
		settings, err := config.Read(ctx, tx)
		if err != nil {
			return err
		}
		if !settings.IDConnect {
			return notAllowed
		}
		now := s.Clock.Now().Unix()
		if req.Action == "list" {
			reply.Notes, err = listSessionNotes(ctx, tx, actor, now, "")
			return err
		}
		x, err := readSession(ctx, tx, req.Session)
		if err != nil {
			return err
		}
		viewer, host, err := x.parties(ctx, tx)
		if err != nil {
			return err
		}
		role := x.role(actor, viewer, host)
		if role == "" || !viewer.matches(x.viewer, x.viewerEpoch) || !viewer.out ||
			!host.matches(x.host, x.hostEpoch) || !host.in {
			return notFound
		}
		if req.Action == "allow" {
			if role != "host" || x.state != "active" || !x.live(now) {
				return notAllowed
			}
			result, err := tx.ExecContext(ctx, `INSERT INTO session_notes(session_id,sender_device,recipient_device,state,expires_at)
				VALUES(?,?,?,'allowed',?) ON CONFLICT(session_id) DO UPDATE SET state='allowed'
				WHERE session_notes.state='allowed' AND session_notes.expires_at>?`, x.id, x.viewer.DeviceUUID, x.host.DeviceUUID,
				now+int64(sessionNoteLifetime/time.Second), now)
			if err != nil {
				return err
			}
			count, err := result.RowsAffected()
			if err == nil && count != 1 {
				return notAllowed
			}
			return err
		}
		var result sql.Result
		switch req.Action {
		case "send":
			if role != "viewer" || x.state != "ended" || !x.started.Valid {
				return notAllowed
			}
			result, err = tx.ExecContext(ctx, `UPDATE session_notes SET state='pending',body=?
				WHERE session_id=? AND state='allowed' AND expires_at>? AND EXISTS
				(SELECT 1 FROM sessions WHERE id=? AND result='ok')`, req.Body, x.id, now, x.id)
			if err == nil {
				count, countErr := result.RowsAffected()
				if countErr != nil || count == 1 {
					return countErr
				}
				// The same submit remains safe after a lost reply, including after the recipient opened it.
				var body string
				err = tx.QueryRowContext(ctx, `SELECT body FROM session_notes WHERE session_id=? AND
					expires_at>? AND state IN ('pending','delivered')`, x.id, now).Scan(&body)
				if errors.Is(err, sql.ErrNoRows) || err == nil && body != req.Body {
					return notAllowed
				}
				return err
			}
		case "open":
			if role != "host" {
				return notAllowed
			}
			result, err = tx.ExecContext(ctx, `UPDATE session_notes SET state='delivered'
				WHERE session_id=? AND state IN ('pending','delivered') AND expires_at>?`, x.id, now)
		case "cancel":
			result, err = tx.ExecContext(ctx, `UPDATE session_notes SET state='closed',body=NULL
				WHERE session_id=? AND state IN ('allowed','pending') AND expires_at>?`, x.id, now)
		case "delete":
			result, err = tx.ExecContext(ctx, `UPDATE session_notes SET state='closed',body=NULL
				WHERE session_id=? AND state='delivered' AND expires_at>?`, x.id, now)
		default:
			return badRequest
		}
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return notFound
		}
		if req.Action == "open" {
			reply.Notes, err = listSessionNotes(ctx, tx, actor, now, x.id)
		}
		return err
	})
	return reply, err
}

func listSessionNotes(ctx context.Context, tx *sql.Tx, actor auth.Actor, now int64, id string) ([]wire.SessionNote, error) {
	rows, err := tx.QueryContext(ctx, `SELECT n.session_id,
		CASE WHEN n.sender_device=? THEN h.name ELSE v.name END,
		CASE WHEN n.sender_device=? THEN h.nid ELSE v.nid END,
		CASE WHEN n.sender_device=? THEN 'outgoing' ELSE 'incoming' END,
		n.state,n.expires_at,CASE WHEN n.sender_device=? OR n.state='delivered' THEN COALESCE(n.body,'') ELSE '' END
		FROM session_notes n JOIN sessions x ON x.id=n.session_id
		JOIN devices v ON v.uuid=x.viewer_device AND v.account_id=x.viewer_account AND v.presence_epoch=x.viewer_epoch AND v.status='active'
		JOIN devices h ON h.uuid=x.host_device AND h.account_id=x.host_account AND h.presence_epoch=x.host_epoch AND h.status='active'
		JOIN accounts va ON va.id=x.viewer_account AND va.status='active' AND COALESCE(json_extract(va.perms_json,'$.idConnectOut'),1)
		JOIN accounts ha ON ha.id=x.host_account AND ha.status='active' AND COALESCE(json_extract(ha.perms_json,'$.idConnectIn'),1)
		WHERE n.expires_at>? AND (n.sender_device=? OR n.recipient_device=?) AND (?='' OR x.id=?)
		AND (n.state IN ('pending','delivered') OR
			n.state='allowed' AND (n.recipient_device=? AND x.state='active' OR x.state='ended' AND x.result='ok'))
		ORDER BY n.expires_at DESC,n.session_id LIMIT 100`,
		actor.DeviceUUID, actor.DeviceUUID, actor.DeviceUUID, actor.DeviceUUID, now,
		actor.DeviceUUID, actor.DeviceUUID, id, id, actor.DeviceUUID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var notes []wire.SessionNote
	for rows.Next() {
		var note wire.SessionNote
		if err := rows.Scan(&note.Session, &note.DeviceName, &note.DeviceNID, &note.Direction, &note.State, &note.ExpiresAt, &note.Body); err != nil {
			return nil, err
		}
		notes = append(notes, note)
	}
	return notes, rows.Err()
}
