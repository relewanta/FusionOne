package cron

import (
	"context"
	"log/slog"
	"time"
)

func (s *Scheduler) notificationLoop() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopChan:
			return
		case <-ticker.C:
			if s.services == nil || s.services.Notifications == nil {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			if err := s.services.Notifications.Process(ctx); err != nil {
				slog.Warn("Customer notifications pending", "error", err)
			}
			cancel()
		}
	}
}
