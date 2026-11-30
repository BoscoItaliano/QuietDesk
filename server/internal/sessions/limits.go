package sessions

import (
	"context"
	"database/sql"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
)

func quota(retry int64) error {
	return auth.Failure{Response: wire.ErrorResponse{Error: wire.APIError{Code: wire.CodeQuotaExceeded,
		Message: "连接请求过于频繁，请稍后再试", RetryAfter: int(max(retry, 1))}}}
}

func (s *Service) admit(ctx context.Context, tx *sql.Tx, actor auth.Actor, target int, limits config.Limits, now int64) error {
	var blockedUntil int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT until FROM session_blocks WHERE account_id=?),0)`, actor.AccountID).Scan(&blockedUntil); err != nil {
		return err
	}
	if blockedUntil > now {
		return quota(blockedUntil - now)
	}
	checks := []struct {
		filter string
		values []any
		policy config.Bucket
	}{
		{"viewer_account=?", []any{actor.AccountID}, limits.SessionAccount},
		{"viewer_account=? AND target_nid=?", []any{actor.AccountID, target}, limits.SessionTarget},
		{"viewer_device=?", []any{actor.DeviceUUID}, limits.SessionDevice},
		{"source_ip=?", []any{actor.IP}, limits.SessionIP},
	}
	for _, check := range checks {
		var count int
		var oldest sql.NullInt64
		period := int64(check.policy.Seconds)
		if err := tx.QueryRowContext(ctx, `SELECT count(*),min(at) FROM session_attempts WHERE at>? AND `+check.filter,
			append([]any{now - period}, check.values...)...).Scan(&count, &oldest); err != nil {
			return err
		}
		if count >= check.policy.Count {
			return quota(oldest.Int64 + period - now)
		}
	}
	var live int
	var firstExpiry sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT count(*),min(expires_at) FROM sessions WHERE viewer_account=? AND state<>'ended' AND expires_at>?`,
		actor.AccountID, now).Scan(&live, &firstExpiry); err != nil {
		return err
	}
	if live >= limits.SessionConcurrent {
		return quota(min(firstExpiry.Int64-now, 5))
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO session_attempts(viewer_account,viewer_device,source_ip,target_nid,at) VALUES(?,?,?,?,?)`,
		actor.AccountID, actor.DeviceUUID, actor.IP, target, now)
	return err
}

func (s *Service) badSecret(ctx context.Context, tx *sql.Tx, item session, actor auth.Actor, now int64) error {
	const day = int64((24 * time.Hour) / time.Second)
	const hour = int64(time.Hour / time.Second)
	settings, err := config.Read(ctx, tx)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET bad_secret_at=? WHERE id=?`, now, item.id); err != nil {
		return err
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM sessions WHERE viewer_account=? AND bad_secret_at>?`, item.viewer.AccountID, now-day).
		Scan(&count); err != nil {
		return err
	}
	log := audit.Log{Clock: s.Clock}
	if count >= settings.Limits.SessionFailureThreshold {
		until := now + int64(settings.Limits.SessionSuspendSeconds)
		updated, err := tx.ExecContext(ctx, `INSERT INTO session_blocks(account_id,until) SELECT id,? FROM accounts WHERE id=?
			ON CONFLICT(account_id) DO UPDATE SET until=excluded.until WHERE session_blocks.until<=?`, until, item.viewer.AccountID, now)
		if err != nil {
			return err
		}
		n, err := updated.RowsAffected()
		if err != nil {
			return err
		}
		if n > 0 {
			if err := log.Write(ctx, tx, audit.Entry{ActorKind: "service", Action: "session.viewer_suspended", Target: item.viewer.AccountID,
				Detail: map[string]any{"until": until}}); err != nil {
				return err
			}
		}
	}
	if err := tx.QueryRowContext(ctx, `SELECT count(DISTINCT viewer_account) FROM sessions WHERE host_device=? AND bad_secret_at>?`,
		item.host.DeviceUUID, now-hour).Scan(&count); err != nil {
		return err
	}
	if count >= 3 {
		var flagged bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM audit WHERE action='session.target_flagged' AND target=? AND at>?)`,
			item.host.DeviceUUID, now-hour).Scan(&flagged); err != nil {
			return err
		}
		if !flagged {
			if err := log.Write(ctx, tx, audit.Entry{ActorKind: "service", Action: "session.target_flagged", Target: item.host.DeviceUUID,
				Detail: map[string]any{"distinctAccounts": count}}); err != nil {
				return err
			}
		}
	}
	return log.Write(ctx, tx, audit.Entry{ActorKind: "device", ActorID: actor.DeviceUUID, IP: actor.IP, Action: "session.bad_secret", Target: item.id})
}
