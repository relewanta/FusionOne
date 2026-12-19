package cron

import (
	"log/slog"
	"time"
)

// Diagnostic expiry must continue during recovery hold and slow native calls.
func (s *Scheduler) r1LogLoop() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopChan:
			return
		case <-s.r1Context().Done():
			return
		default:
		}
		if _, err := s.logs.Prune(); err != nil {
			slog.Error("Private log expiry unavailable")
		}
		select {
		case <-s.stopChan:
			return
		case <-s.r1Context().Done():
			return
		case <-ticker.C:
		}
	}
}
