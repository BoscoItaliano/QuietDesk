package audit

import (
	"context"
	"encoding/json"

	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/store"
)

type Entry struct {
	ActorKind string
	ActorID   string
	Action    string
	Target    string
	IP        string
	Detail    map[string]any
}

type Log struct {
	Clock clock.Clock
}

func (l Log) Write(ctx context.Context, db store.DBTX, entry Entry) error {
	detail := entry.Detail
	if detail == nil {
		detail = map[string]any{}
	}
	encoded, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO audit
		(at, actor_kind, actor_id, action, target, ip, detail_json) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		l.Clock.Now().Unix(), entry.ActorKind, entry.ActorID, entry.Action, entry.Target, entry.IP, string(encoded))
	return err
}
