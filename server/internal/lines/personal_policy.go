package lines

import (
	"context"
	"database/sql"
	"slices"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/outbound"
	"quietdesk/server/internal/store"
)

// Publish a single catalog and directory revision when both switches change together.
func (s *Service) LinePermissionsChanged(ctx context.Context, tx *sql.Tx, account string, personal, public bool) error {
	if !personal {
		if !public {
			return nil
		}
		return s.accountLinesChanged(ctx, tx, []string{account})
	}
	result, err := tx.ExecContext(ctx, "UPDATE account_lines SET revision=revision+1 WHERE account_id=?", account)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 0 && !public {
		var hasRelay bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM account_relay_configs WHERE account_id=?)",
			account).Scan(&hasRelay); err != nil {
			return err
		}
		if !hasRelay {
			return nil
		}
		return s.relayConfigsChanged(ctx, tx, account)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM device_nodes WHERE account_id=?
		AND line_id IN (SELECT id FROM account_lines WHERE account_id=?)`, account, account); err != nil {
		return err
	}
	return s.accountLinesChanged(ctx, tx, []string{account})
}

func (s *Service) SetPersonalPolicy(ctx context.Context, actor auth.Actor, enabled bool, allowlist []string) error {
	prefixes, err := outbound.ParseAllowlist(allowlist)
	if err != nil {
		return personalInputError("允许名单仅支持有效的 IP 地址或 CIDR 网段")
	}
	normalized := make([]string, 0, len(prefixes))
	for _, prefix := range prefixes {
		normalized = append(normalized, prefix.String())
	}
	slices.Sort(normalized)
	normalized = slices.Compact(normalized)
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var super bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM accounts
			WHERE id=? AND status='active' AND role='superadmin')`, actor.AccountID).Scan(&super); err != nil {
			return err
		}
		if !super {
			return auth.Reject(wire.CodeNotAllowed, "只有超级管理员可更改个人线路策略")
		}
		access, err := config.Read(ctx, tx)
		if err != nil {
			return err
		}
		if access.PersonalLines == enabled && slices.Equal(access.PersonalLineAllowlist, normalized) {
			return nil
		}
		if err := config.UpdateTx(ctx, tx, func(settings *config.Settings) error {
			settings.PersonalLines, settings.PersonalLineAllowlist = enabled, normalized
			return nil
		}); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE account_lines SET revision=revision+1"); err != nil {
			return err
		}
		if !enabled {
			if _, err := tx.ExecContext(ctx, `DELETE FROM device_nodes WHERE line_id IN (SELECT id FROM account_lines)`); err != nil {
				return err
			}
		}
		rows, err := tx.QueryContext(ctx, "SELECT DISTINCT account_id FROM account_lines ORDER BY account_id")
		if err != nil {
			return err
		}
		var accounts []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			accounts = append(accounts, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if err := s.accountLinesChanged(ctx, tx, accounts); err != nil {
			return err
		}
		return (audit.Log{Clock: s.clock}).Write(ctx, tx, audit.Entry{ActorKind: "admin",
			ActorID: actor.AccountID, IP: actor.IP, Action: "personal.lines.policy",
			Detail: map[string]any{"enabled": enabled, "allowlistEntries": len(normalized)}})
	})
}
