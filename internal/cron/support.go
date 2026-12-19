package cron

import (
	"context"
	"log/slog"
	"time"
)

func (s *Scheduler) supportLoop() {
	timer := time.NewTicker(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-s.stopChan:
			return
		case <-timer.C:
			if s.services == nil || s.services.Support == nil {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			if err := s.services.Support.DeliverSupportNotifications(ctx); err != nil {
				slog.Warn("Support notifications pending", "error", err)
			}
			cancel()
		}
	}
}
