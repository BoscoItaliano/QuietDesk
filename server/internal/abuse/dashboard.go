package abuse

import (
	"context"
	"database/sql"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/secret"
)

type DeviceBan struct {
	UUID, Account string
	NID           int
	Created       int64
}
type AccountBan struct {
	Account, Reason string
	Expires         *int64
	Created         int64
}
type IPBlock struct {
	Prefix  string
	Expires *int64
}
type Report struct {
	ID, Reason, Status, Note string
	NID                      int
	Created                  int64
}
type FlaggedTarget struct {
	UUID  string
	NID   int
	Count int
}
type Suspension struct {
	Account string
	Until   int64
}
type Dashboard struct {
	DeviceBans  []DeviceBan
	AccountBans []AccountBan
	IPBlocks    []IPBlock
	Domains     []string
	Reports     []Report
	Flags       []FlaggedTarget
	Suspensions []Suspension
	Selected    *Report
}

func (s *Service) Dashboard(ctx context.Context, actor auth.Actor, reportID string) (Dashboard, error) {
	var page Dashboard
	if err := authorize(ctx, s.DB, actor, ""); err != nil {
		return page, err
	}
	var err error
	page.DeviceBans, err = listRows(ctx, s.DB, `SELECT b.device_uuid,b.account_id,COALESCE(d.nid,0),b.created_at
		FROM device_bans b LEFT JOIN devices d ON d.uuid=b.device_uuid ORDER BY b.created_at DESC,b.device_uuid LIMIT 100`,
		func(r *sql.Rows, a *DeviceBan) error { return r.Scan(&a.UUID, &a.Account, &a.NID, &a.Created) })
	if err != nil {
		return page, err
	}
	page.AccountBans, err = listRows(ctx, s.DB, "SELECT account_id,reason,expires_at,created_at FROM account_bans ORDER BY created_at DESC,account_id LIMIT 100",
		func(r *sql.Rows, a *AccountBan) error { return r.Scan(&a.Account, &a.Reason, &a.Expires, &a.Created) })
	if err != nil {
		return page, err
	}
	page.IPBlocks, err = listRows(ctx, s.DB, "SELECT prefix,expires_at FROM ip_blocks ORDER BY created_at DESC,prefix LIMIT 100",
		func(r *sql.Rows, a *IPBlock) error { return r.Scan(&a.Prefix, &a.Expires) })
	if err != nil {
		return page, err
	}
	page.Domains, err = listRows(ctx, s.DB, "SELECT domain FROM email_domain_blocks ORDER BY created_at DESC,domain LIMIT 100",
		func(r *sql.Rows, a *string) error { return r.Scan(a) })
	if err != nil {
		return page, err
	}
	page.Reports, err = listRows(ctx, s.DB, `SELECT id,reason,status,target_nid,created_at FROM reports
		ORDER BY status<>'pending',created_at DESC,id LIMIT 100`, scanReport)
	if err != nil {
		return page, err
	}
	now := s.Clock.Now().Unix()
	page.Flags, err = listRows(ctx, s.DB, `SELECT host_device,host_nid,COUNT(DISTINCT viewer_account)
		FROM sessions WHERE bad_secret_at>? GROUP BY host_device,host_nid
		HAVING COUNT(DISTINCT viewer_account)>=3 ORDER BY 3 DESC,host_device LIMIT 100`,
		func(r *sql.Rows, a *FlaggedTarget) error { return r.Scan(&a.UUID, &a.NID, &a.Count) }, now-3600)
	if err != nil {
		return page, err
	}
	page.Suspensions, err = listRows(ctx, s.DB, "SELECT account_id,until FROM session_blocks WHERE until>? ORDER BY until DESC,account_id LIMIT 100",
		func(r *sql.Rows, a *Suspension) error { return r.Scan(&a.Account, &a.Until) }, now)
	if err != nil || reportID == "" {
		return page, err
	}
	if !wire.ValidUUID(reportID) {
		return page, notFound()
	}
	var item Report
	var note []byte
	err = s.DB.QueryRowContext(ctx, "SELECT id,reason,status,target_nid,created_at,note FROM reports WHERE id=?", reportID).
		Scan(&item.ID, &item.Reason, &item.Status, &item.NID, &item.Created, &note)
	if err == sql.ErrNoRows {
		return page, notFound()
	}
	if err != nil {
		return page, err
	}
	if note != nil {
		plain, err := s.Cipher.Open(note, secret.AbuseReportAAD(item.ID))
		if err != nil {
			return page, err
		}
		item.Note = string(plain)
		clear(plain)
	}
	page.Selected = &item
	return page, nil
}

func scanReport(rows *sql.Rows, item *Report) error {
	return rows.Scan(&item.ID, &item.Reason, &item.Status, &item.NID, &item.Created)
}

func listRows[T any](ctx context.Context, db *sql.DB, query string, scan func(*sql.Rows, *T) error, args ...any) ([]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var values []T
	for rows.Next() {
		var value T
		if err := scan(rows, &value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}
