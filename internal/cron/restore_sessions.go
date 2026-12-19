package cron

import (
	"context"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/db/v1candidate"
	"time"
)

// Startup-only binding. Actual native callbacks must additionally carry the
// same reader fence; a scheduler availability read alone has a TOCTOU window.
func (s *Scheduler) SetR1RestoreSessions(reader *v1candidate.RestoreSessionReader, now func() time.Time) error {
	if reader == nil || now == nil || s.r1VPN == nil || !s.r1Queue.UsesRestoreReader(reader) || s.r1RestoreCheck != nil {
		return auth.ErrRestoreSession
	}
	s.r1RestoreCheck = func(ctx context.Context) error {
		p, err := reader.ReadSessionPolicy(ctx)
		if err != nil {
			return auth.ErrRestoreSession
		}
		return p.Available(now())
	}
	return nil
}
func (s *Scheduler) checkRestore(ctx context.Context) error {
	if s.r1RestoreCheck == nil {
		return nil
	}
	return s.r1RestoreCheck(ctx)
}
func (s *Scheduler) runR1Notifications(ctx context.Context) error {
	if err := s.checkRestore(ctx); err != nil {
		return err
	}
	if s.r1Notifications == nil {
		return nil
	}
	return s.r1Notifications(ctx)
}
