package cron

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

func (s *Scheduler) SetR1Finance(run func(context.Context) error) error {
	if s.r1VPN == nil || s.r1Finance != nil || s.r1Started || run == nil {
		return errors.New("canonical_finance_binding_required")
	}
	s.r1Finance = run
	return nil
}
func (s *Scheduler) r1FinanceLoop() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopChan:
			return
		default:
		}
		ctx, cancel := context.WithTimeout(s.r1Context(), 15*time.Second)
		if err := s.r1Finance(ctx); err != nil {
			slog.Warn("R1 financial work remains pending")
		}
		cancel()
		select {
		case <-s.stopChan:
			return
		case <-ticker.C:
		}
	}
}
