package web

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"net/http"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/store"
)

type webSessionItem struct {
	ID, IP, Browser   string
	Created, LastSeen int64
	Current           bool
}

func webSessionID(digest []byte) string {
	key := sha256.New()
	key.Write([]byte("quietdesk web session management v1\x00"))
	key.Write(digest)
	return base64.RawURLEncoding.EncodeToString(key.Sum(nil))
}

func (w *Web) securitySessions(ctx context.Context, session *Session) ([]webSessionItem, error) {
	now := w.Clock.Now()
	rows, err := w.DB.QueryContext(ctx, `SELECT id_hash,created_at,last_seen_at,ip,user_agent
		FROM web_sessions WHERE account_id=? AND expires_at>? AND last_seen_at>? ORDER BY last_seen_at DESC,id_hash`,
		session.Account.ID, now.Unix(), now.Add(-12*time.Hour).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []webSessionItem
	for rows.Next() {
		var item webSessionItem
		var digest []byte
		if err := rows.Scan(&digest, &item.Created, &item.LastSeen, &item.IP, &item.Browser); err != nil {
			return nil, err
		}
		item.ID = webSessionID(digest)
		item.Current = subtle.ConstantTimeCompare(digest, session.digest) == 1
		result = append(result, item)
	}
	return result, rows.Err()
}

func (w *Web) revokeWebSessions(request *http.Request, session *Session, id string, all bool) (bool, error) {
	ctx := request.Context()
	current := all
	err := store.Transaction(ctx, w.DB, func(tx *sql.Tx) error {
		var count int64
		if all {
			deleted, err := tx.ExecContext(ctx, `DELETE FROM web_sessions WHERE account_id=?`, session.Account.ID)
			if err != nil {
				return err
			}
			count, err = deleted.RowsAffected()
			if err != nil {
				return err
			}
		} else {
			if _, err := auth.TokenDigest(id); err != nil {
				return badInput("网页会话无效")
			}
			rows, err := tx.QueryContext(ctx, `SELECT id_hash FROM web_sessions WHERE account_id=?`, session.Account.ID)
			if err != nil {
				return err
			}
			var target []byte
			for rows.Next() {
				var digest []byte
				if err := rows.Scan(&digest); err != nil {
					rows.Close()
					return err
				}
				if subtle.ConstantTimeCompare([]byte(webSessionID(digest)), []byte(id)) == 1 {
					target = digest
				}
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
			if target == nil {
				return auth.Reject(wire.CodeNotFound, "网页会话不存在或已退出")
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM web_sessions WHERE account_id=? AND id_hash=?`,
				session.Account.ID, target); err != nil {
				return err
			}
			current = subtle.ConstantTimeCompare(target, session.digest) == 1
			count = 1
		}
		return w.audit.Write(ctx, tx, audit.Entry{ActorKind: "user", ActorID: session.Account.ID,
			Action: "web.sessions.revoke", Target: session.Account.ID, IP: w.ClientIP(request),
			Detail: map[string]any{"all": all, "count": count}})
	})
	return current, err
}

func (w *Web) setupOnly(ctx context.Context, tx store.DBTX, account wire.AccountSummary) (bool, error) {
	settings, err := config.Read(ctx, tx)
	if err != nil || !settings.RequireTOTP(account.Role) {
		return false, err
	}
	var enabled bool
	err = tx.QueryRowContext(ctx, `SELECT totp_enabled FROM accounts WHERE id=?`, account.ID).Scan(&enabled)
	return !enabled, err
}
