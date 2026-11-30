package events

import (
	"context"
	"log/slog"

	"quietdesk/account/wire"
	"quietdesk/server/internal/store"
)

type Notification struct {
	AccountID     string
	DeviceUUID    string
	ExcludeDevice string
	Type          wire.EventType
	Data          any
}

type Publisher interface {
	Publish(context.Context, store.DBTX, Notification) error
}

type Log struct{ Logger *slog.Logger }

func (l Log) Publish(_ context.Context, _ store.DBTX, notice Notification) error {
	if l.Logger != nil {
		l.Logger.Debug("account event recorded", "type", notice.Type)
	}
	return nil
}
