package sessions

import (
	"context"
	"database/sql"

	"quietdesk/account/wire"
)

// RecordAccountReport merges a validated report with its peer in the audit transaction.
func RecordAccountReport(ctx context.Context, tx *sql.Tx, account, reporter string, report wire.SessionAuditRequest, now int64) error {
	viewer, host := reporter, report.Peer
	role := "viewer"
	if report.Role == "host" {
		viewer, host = host, viewer
		role = "host"
	}
	if viewer == host {
		return nil
	}
	s, e := report.StartedAt, report.EndedAt
	if e > now {
		s -= e - now
		e = now
	}
	s = max(1, s)
	e = max(e, s)

	// Bound the work inside the write transaction even for a long device history.
	var id int64
	var hasViewer bool
	start := role + "_started_at"
	err := tx.QueryRowContext(ctx, `SELECT id,viewer_started_at IS NOT NULL FROM (
		SELECT id,started_at,ended_at,viewer_started_at,host_started_at FROM account_sessions
		WHERE account_id=? AND viewer_device=? AND host_device=? AND started_at<=?+120
		ORDER BY started_at DESC,id DESC LIMIT 64)
		WHERE `+start+`=? OR (`+start+` IS NULL AND ended_at>=?-120)
		ORDER BY `+start+` IS NULL,abs(started_at-?),id LIMIT 1`, account, viewer, host, e, report.StartedAt, s, s).Scan(&id, &hasViewer)
	fields := start + "," + role + "_ended_at," + role + "_sent," + role + "_received," + role + "_direct_sent," + role + "_direct_received"
	var sent, received, directSent, directReceived *int64
	if t := report.Traffic; t != nil {
		sent, received, directSent, directReceived = &t.Sent, &t.Received, t.DirectSent, t.DirectReceived
		if directSent == nil && (report.Route == "lan" || role == "viewer" && report.Route == "publicDirect") {
			directSent, directReceived = sent, received
		}
	}
	args := []any{report.StartedAt, report.EndedAt, sent, received, directSent, directReceived}
	switch err {
	case sql.ErrNoRows:
		err = tx.QueryRowContext(ctx, `INSERT INTO account_sessions(account_id,viewer_device,host_device,route,result,started_at,ended_at,received_at,`+fields+`)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?) RETURNING id`, append([]any{account, viewer, host, report.Route, report.Result, s, e, now}, args...)...).Scan(&id)
	case nil:
		query := `UPDATE account_sessions SET (` + fields + `)=(?,?,?,?,?,?)`
		if role == "viewer" || !hasViewer {
			query += `,route=?,result=?,started_at=?,ended_at=?`
			args = append(args, report.Route, report.Result, s, e)
		}
		_, err = tx.ExecContext(ctx, query+" WHERE id=?", append(args, id)...)
	}
	if err != nil {
		return err
	}
	// Each role supplies both directions or neither. Normalization bounds each direct count by its total.
	_, err = tx.ExecContext(ctx, `UPDATE account_sessions SET
 bytes=CASE WHEN viewer_sent IS NOT NULL OR host_sent IS NOT NULL THEN
 max(ifnull(viewer_sent,0),ifnull(host_received,0))+max(ifnull(host_sent,0),ifnull(viewer_received,0)) END,
 direct_bytes=CASE WHEN viewer_direct_sent IS NOT NULL OR host_direct_sent IS NOT NULL THEN
 max(ifnull(viewer_direct_sent,0),ifnull(host_direct_received,0))+max(ifnull(host_direct_sent,0),ifnull(viewer_direct_received,0)) END
 WHERE id=?`, id)
	return err
}
