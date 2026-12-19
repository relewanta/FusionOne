package cron

import (
	"context"
	"errors"
	"sync"
)

// Explicit R1 startup only. Legacy jobs/bots are never started through this API.
func (s *Scheduler) StartR1(parent context.Context) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.r1VPN == nil || s.r1Started || parent == nil {
		return errors.New("r1_lifecycle_start_required")
	}
	select {
	case <-s.stopChan:
		return errors.New("scheduler_already_stopped")
	default:
	}
	s.r1Root, s.r1Cancel = context.WithCancel(parent)
	s.r1Done = make(chan struct{})
	s.r1Started = true
	var workers sync.WaitGroup
	start := func(run func()) { workers.Add(1); go func() { defer workers.Done(); run() }() }
	start(s.vpnLoop)
	if s.logs != nil {
		start(s.r1LogLoop)
	}
	if s.r1SupportFiles != nil {
		start(s.r1SupportFileLoop)
	}
	if s.r1Finance != nil {
		start(s.r1FinanceLoop)
	}
	if s.r1Notifications != nil {
		start(s.r1NotificationLoop)
	}
	go func() { workers.Wait(); close(s.r1Done) }()
	go func() {
		select {
		case <-s.r1Root.Done():
			s.Stop()
		case <-s.stopChan:
		}
	}()
	return nil
}
func (s *Scheduler) r1Context() context.Context {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.r1Root != nil {
		return s.r1Root
	}
	return context.Background()
}

// Stop is idempotent; Drain waits for actual consumer completion, including
// bounded unknown-outcome/notification acknowledgements, before DB can close.
func (s *Scheduler) Drain(ctx context.Context) error {
	s.Stop()
	s.lifecycleMu.Lock()
	done := s.r1Done
	started := s.r1Started
	s.lifecycleMu.Unlock()
	if !started {
		return errors.New("r1_lifecycle_not_started")
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
