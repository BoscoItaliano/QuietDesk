package abuse

import (
	"context"
	"database/sql"
	"errors"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/secret"
	"quietdesk/server/internal/store"
)

const reportWindowSeconds = 24 * 60 * 60

func (s *Service) SubmitReport(ctx context.Context, actor auth.Actor, request wire.ReportRequest) (wire.ReportResponse, error) {
	if !request.Valid() {
		return wire.ReportResponse{}, badInput("举报目标、分类或说明无效")
	}
	var accepted wire.ReportResponse
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := auth.RequireActive(ctx, tx, actor); err != nil {
			return err
		}
		var nid int
		if request.TargetNID != nil {
			nid = *request.TargetNID
		}
		var session, opponentAccount, opponentDevice string
		var opponentNID int
		err := tx.QueryRowContext(ctx, `WITH visited AS (
			SELECT s.id,s.created_at,
				CASE WHEN s.viewer_device=?2 THEN s.host_account ELSE s.viewer_account END AS other_account,
				CASE WHEN s.viewer_device=?2 THEN s.host_device ELSE s.viewer_device END AS other_device,
				CASE WHEN s.viewer_device=?2 THEN s.host_nid ELSE s.viewer_nid END AS other_nid
			FROM sessions s
			WHERE ((s.viewer_account=?1 AND s.viewer_device=?2) OR (s.host_account=?1 AND s.host_device=?2))
			AND (?3='' OR s.id=?3)
			AND (s.started_at IS NOT NULL OR EXISTS(SELECT 1 FROM events e
				WHERE e.type='session.incoming' AND e.account_id=s.host_account AND e.device_uuid=s.host_device
				AND json_extract(e.data_json,'$.session')=s.id))
		)
		SELECT id,other_account,other_device,other_nid FROM visited
		WHERE (?4=0 OR other_nid=?4) AND EXISTS(SELECT 1 FROM accounts a WHERE a.id=other_account)
		ORDER BY created_at DESC,id LIMIT 1`, actor.AccountID, actor.DeviceUUID, request.Session, nid).
			Scan(&session, &opponentAccount, &opponentDevice, &opponentNID)
		if errors.Is(err, sql.ErrNoRows) {
			return notFound()
		}
		if err != nil {
			return err
		}
		settings, err := config.Read(ctx, tx)
		if err != nil {
			return err
		}
		now := s.Clock.Now().Unix()
		var count int
		var first sql.NullInt64
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*),MIN(at) FROM report_usage WHERE account_id=? AND at>?",
			actor.AccountID, now-reportWindowSeconds).Scan(&count, &first); err != nil {
			return err
		}
		if count >= settings.Limits.ReportAccount {
			return auth.Limited(int(first.Int64 + reportWindowSeconds - now))
		}
		id, err := auth.NewUUID()
		if err != nil {
			return err
		}
		var note []byte
		if request.Note != "" {
			plain := []byte(request.Note)
			note = s.Cipher.Seal(plain, secret.AbuseReportAAD(id))
			clear(plain)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO reports(id,reporter_account,reporter_device,target_account,target_device,target_nid,session_id,reason,note,created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?)`, id, actor.AccountID, actor.DeviceUUID, opponentAccount, opponentDevice, opponentNID, session, request.Reason, note, now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO report_usage(account_id,at) VALUES(?,?)", actor.AccountID, now); err != nil {
			return err
		}
		if err := (audit.Log{Clock: s.Clock}).Write(ctx, tx, audit.Entry{ActorKind: "device", ActorID: actor.DeviceUUID,
			AccountID: actor.AccountID, Action: "abuse.report.submit", Target: id, IP: actor.IP}); err != nil {
			return err
		}
		accepted.ID = id
		return nil
	})
	if err != nil {
		return wire.ReportResponse{}, err
	}
	return accepted, nil
}

func (s *Service) ResolveReport(ctx context.Context, actor auth.Actor, id, disposition string, reason string, expires *int64) error {
	if !wire.ValidUUID(id) {
		return notFound()
	}
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		var account, device string
		err := tx.QueryRowContext(ctx, "SELECT target_account,target_device FROM reports WHERE id=? AND status='pending'", id).
			Scan(&account, &device)
		if errors.Is(err, sql.ErrNoRows) {
			return notFound()
		}
		if err != nil {
			return err
		}
		status := "handled"
		switch disposition {
		case "handled", "ignored":
			if err := authorize(ctx, tx, actor, ""); err != nil {
				return err
			}
			status = disposition
		case "ban-device":
			var stillOwned bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM devices WHERE uuid=? AND account_id=?)", device, account).
				Scan(&stillOwned); err != nil {
				return err
			}
			if !stillOwned {
				return notFound()
			}
			if err := s.banDevice(ctx, tx, actor, device); err != nil {
				return err
			}
		case "ban-account":
			if err := s.banAccount(ctx, tx, actor, account, reason, expires); err != nil {
				return err
			}
		default:
			return badInput("请选择举报处置方式")
		}
		if _, err := tx.ExecContext(ctx, "UPDATE reports SET status=? WHERE id=?", status, id); err != nil {
			return err
		}
		return s.record(ctx, tx, actor, "abuse.report."+disposition, id, account)
	})
}
