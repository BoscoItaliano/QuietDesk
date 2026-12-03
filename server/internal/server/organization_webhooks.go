package server

import (
	"context"
	"time"

	"quietdesk/server/internal/events"
)

func (s *Services) startOrganizationWebhooks(ctx context.Context) {
	if ctx == nil {
		return
	}
	worker := events.NewWebhookWorker(s.db, s.ring.Clock, s.ring.Cipher)
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			for i := 0; i < 16 && ctx.Err() == nil; i++ {
				worked, err := worker.Deliver(ctx)
				if err != nil && ctx.Err() == nil && s.logger != nil {
					s.logger.Error("organization webhook queue update failed")
				}
				if err != nil || !worked {
					break
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}
