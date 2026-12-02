package audit

import (
	"context"
	"encoding/json"

	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/store"
)

type Entry struct {
	ActorKind                                                    string
	ActorID                                                      string
	AccountID                                                    string
	Action                                                       string
	Target                                                       string
	IP                                                           string
	Detail                                                       map[string]any
	OrganizationID, Outcome, CorrelationID, OrganizationResource string
}

type operator struct{ accountID, ip string }
type operatorKey struct{}

func WithOperator(ctx context.Context, accountID, ip string) context.Context {
	return context.WithValue(ctx, operatorKey{}, operator{accountID, ip})
}

type Log struct {
	Clock clock.Clock
}

func (l Log) Write(ctx context.Context, db store.DBTX, entry Entry) error {
	if principal, ok := ctx.Value(operatorKey{}).(operator); ok {
		entry.ActorKind, entry.ActorID, entry.IP = "admin", principal.accountID, principal.ip
	}
	detail := entry.Detail
	if detail == nil {
		detail = map[string]any{}
	}
	encoded, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO audit
		(at, actor_kind, actor_id, action, target, ip, detail_json, account_id, organization_id, outcome, correlation_id, organization_resource)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?,''), NULLIF(?,''), NULLIF(?,''), NULLIF(?,''))`,
		l.Clock.Now().Unix(), entry.ActorKind, entry.ActorID, entry.Action, entry.Target, entry.IP, string(encoded), entry.AccountID, entry.OrganizationID, entry.Outcome, entry.CorrelationID, entry.OrganizationResource)
	return err
}
