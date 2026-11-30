package sessions

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
)

func (s *Service) EndAccountTx(ctx context.Context, tx *sql.Tx, account string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT `+sessionFields+` FROM sessions
		WHERE state<>'ended' AND (viewer_account=? OR host_account=?)`, account, account)
	if err != nil {
		return nil, err
	}
	var sessions []session
	for rows.Next() {
		item, err := scanSession(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		sessions = append(sessions, item)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	var dirty []string
	now := s.Clock.Now().Unix()
	for _, item := range sessions {
		var instance string
		if item.state == "preparing" {
			instance, err = deleteGrant(ctx, tx, item.id)
			if err == nil {
				_, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE id=?", item.id)
			}
		} else {
			instance, err = s.finish(ctx, tx, item, auth.Actor{}, "service", wire.SessionFailed, now)
		}
		if err != nil {
			return nil, err
		}
		if instance != "" && !slices.Contains(dirty, instance) {
			dirty = append(dirty, instance)
		}
	}
	return dirty, nil
}

func (s *Service) RevokeAccountGrants(ctx context.Context, instances []string) {
	for _, id := range instances {
		s.scheduleCleanup(ctx, id)
	}
}
