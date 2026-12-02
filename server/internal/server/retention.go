package server

import (
	"context"
	"time"

	"quietdesk/server/internal/retention"
)

func (s *Services) startRetention(ctx context.Context) {
	if ctx == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			if err := s.Devices.SweepWake(ctx); err != nil && ctx.Err() == nil && s.logger != nil {
				s.logger.Error("wake task sweep failed")
			}
			if err := retention.Sweep(ctx, s.db, s.ring.Clock.Now()); err != nil && ctx.Err() == nil && s.logger != nil {
				s.logger.Error("data retention sweep failed")
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}
