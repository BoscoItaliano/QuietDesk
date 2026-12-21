package web

import (
	"context"
	"database/sql"
	"net/http"
	"strconv"

	protocol "quietdesk/relay"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/relay"
	"quietdesk/server/internal/store"
)

func relayUsageNumber(request *http.Request, field string, optional bool) (*int64, error) {
	raw := collected(request, field)
	if raw == "" && optional {
		return nil, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 0 {
		return nil, badInput("中继限速和流量上限须为非负整数")
	}
	return &value, nil
}

func relayUsageFields(request *http.Request, optional bool) (relay.UsageOverrides, error) {
	kbps, err := relayUsageNumber(request, "relayKbps", optional)
	if err != nil {
		return relay.UsageOverrides{}, err
	}
	daily, err := relayUsageNumber(request, "relayDailyBytes", optional)
	return relay.UsageOverrides{Kbps: kbps, DailyBytes: daily}, err
}

type accountRelayUsage struct {
	Today     int64
	Overrides relay.UsageOverrides
	Effective config.RelayPolicy
	History   []relay.DailyUsage
}

func (w *Web) relayUsageFor(ctx context.Context, account string, days int64) (accountRelayUsage, error) {
	settings, err := config.Read(ctx, w.DB)
	if err != nil {
		return accountRelayUsage{}, err
	}
	overrides, err := relay.ReadUsageOverrides(ctx, w.DB, account)
	if err != nil {
		return accountRelayUsage{}, err
	}
	today := protocol.UsageDay(w.Clock.Now())
	history, err := relay.AccountUsage(ctx, w.DB, account, today-days+1, today)
	return accountRelayUsage{Today: today, Overrides: overrides, Effective: overrides.Apply(settings.Relay), History: history}, err
}

func (w *Web) updateRelayUsage(ctx context.Context, request *http.Request, session *Session, item accountItem) error {
	overrides, err := relayUsageFields(request, true)
	if err != nil {
		return err
	}
	return store.Transaction(ctx, w.DB, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "UPDATE accounts SET relay_rate_kbps=?,relay_daily_bytes=?,updated_at=? WHERE id=? AND role=?",
			overrides.Kbps, overrides.DailyBytes, w.Clock.Now().Unix(), item.ID, item.Role)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count == 0 {
			return badInput("账号已更新，请刷新页面后重试")
		}
		return w.record(ctx, tx, session, request, "admin.account.relay-usage", item.ID)
	})
}
