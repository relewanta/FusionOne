package cron

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

func (s *Scheduler) SetR1SupportFiles(run func(context.Context) error) error {
	if run == nil || s.r1SupportFiles != nil || s.r1Started || s.r1VPN == nil {
		return errors.New("r1_support_file_profile_required")
	}
	s.r1SupportFiles = run
	return nil
}
func (s *Scheduler) r1SupportFileLoop() {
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
		ctx, cancel := context.WithTimeout(s.r1Context(), 30*time.Second)
		if err := s.checkRestore(ctx); err == nil {
			if err = s.r1SupportFiles(ctx); err != nil {
				slog.Warn("R1 support attachment cleanup remains pending")
			}
		}
		cancel()
		select {
		case <-s.stopChan:
			return
		case <-s.r1Context().Done():
			return
		case <-ticker.C:
		}
	}
}
