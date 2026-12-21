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
	fields := start + "," + role + "_ended_at"
	if err == sql.ErrNoRows {
		_, err = tx.ExecContext(ctx, `INSERT INTO account_sessions(account_id,viewer_device,host_device,route,result,started_at,ended_at,received_at,`+fields+`)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, account, viewer, host, report.Route, report.Result, s, e, now, report.StartedAt, report.EndedAt)
		return err
	}
	if err != nil {
		return err
	}
	query := `UPDATE account_sessions SET (` + fields + `)=(?,?)`
	args := []any{report.StartedAt, report.EndedAt}
	if role == "viewer" || !hasViewer {
		query += `,route=?,result=?,started_at=?,ended_at=?`
		args = append(args, report.Route, report.Result, s, e)
	}
	_, err = tx.ExecContext(ctx, query+" WHERE id=?", append(args, id)...)
	return err
}
