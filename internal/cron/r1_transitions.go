package cron

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
)

// Startup-only canonical profile. No legacy jobs run through StartR1.
// Reuses this scheduler's existing five-second VPN loop; no Redis dependency.
func (s *Scheduler) SetR1Transitions(p *v1candidate.TransitionProcessor, q *v1candidate.VPNQueue) error {
	if s.r1VPN != nil || p == nil || !p.OwnsQueue(q) {
		return errors.New("r1_transition_profile_required")
	}
	s.r1Queue = q
	s.r1VPN = func(ctx context.Context) error { return p.Advance(ctx, q, 50, 4) }
	return nil
}

// SetR1InboundSafety refreshes actual Panel membership before native writes.
// A failed observation never extends freshness; existing safety expiry closes
// access, and a later tick retries the read without repeating a native write.
func (s *Scheduler) SetR1InboundSafety(g *v1candidate.InboundGuard) error {
	if s.r1Started || s.r1VPN == nil || s.r1InboundSafety != nil || g == nil || !g.OwnsQueue(s.r1Queue) {
		return errors.New("coherent_r1_inbound_guard_required")
	}
	s.r1InboundSafety = periodicInboundSafety(func(ctx context.Context) error { _, err := g.Audit(ctx); return err }, func(context.Context) error { return nil })
	return nil
}

func periodicInboundSafety(audit, previous func(context.Context) error) func(context.Context) error {
	var mu sync.Mutex
	var last time.Time
	return func(ctx context.Context) error {
		mu.Lock()
		var auditErr error
		if last.IsZero() || time.Since(last) >= time.Minute {
			call, cancel := context.WithTimeout(ctx, 10*time.Second)
			auditErr = audit(call)
			cancel()
			if auditErr == nil {
				last = time.Now()
			}
		}
		mu.Unlock()
		return errors.Join(auditErr, previous(ctx))
	}
}
func (s *Scheduler) runR1VPNTick() {
	ctx, cancel := context.WithTimeout(s.r1Context(), 15*time.Second)
	defer cancel()
	if err := s.runR1SourcesOnce(ctx); err != nil {
		slog.Warn("R1 transitions or benefits remain pending")
	}
}

// RunR1Once is the same bounded tick used by startup/catch-up and integration
// tests. Local sources run first; a failed/unknown native write cannot erase them.
func (s *Scheduler) RunR1Once(ctx context.Context) error {
	sourceError := s.runR1SourcesOnce(ctx)
	var noticeError error
	if s.r1Notifications != nil {
		noticeError = s.runR1Notifications(ctx)
	}
	return errors.Join(sourceError, noticeError)
}
func (s *Scheduler) runR1SourcesOnce(ctx context.Context) error {
	if err := s.checkRestore(ctx); err != nil {
		return err
	}
	if s.r1VPN == nil {
		return errors.New("r1_transition_profile_required")
	}
	var inboundError error
	if s.r1InboundSafety != nil {
		inboundError = s.r1InboundSafety(ctx)
	}
	var sourceError error
	if s.r1Benefits != nil {
		local, cancel := context.WithTimeout(ctx, 5*time.Second)
		sourceError = s.r1Benefits.Run(local, 50)
		cancel()
	}
	var provisionError error
	if s.r1Provision != nil {
		call, cancel := context.WithTimeout(ctx, 5*time.Second)
		provisionError = s.r1Provision(call)
		cancel()
	}
	nativeError := s.r1VPN(ctx)
	var quotaError error
	if s.r1Quota != nil {
		call, cancel := context.WithTimeout(ctx, 5*time.Second)
		quotaError = s.r1Quota(call)
		cancel()
	}
	return errors.Join(inboundError, sourceError, provisionError, nativeError, quotaError)
}

func (s *Scheduler) SetR1InitialProvisioning(w *v1candidate.InitialProvisioner) error {
	if s.r1Started || s.r1Provision != nil || w == nil || !w.OwnsQueue(s.r1Queue) || s.r1RestoreCheck == nil {
		return errors.New("r1_initial_provision_profile_required")
	}
	s.r1Provision = func(ctx context.Context) error {
		return w.Run(actor.WithContext(ctx, actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: v1candidate.InitialProvisionWorker}))
	}
	return nil
}

// Same scheduler, independent bounded I/O: slow delivery cannot delay safety
// work and an overloaded native backlog cannot starve delivery indefinitely.
func (s *Scheduler) r1NotificationLoop() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopChan:
			return
		default:
		}
		ctx, cancel := context.WithTimeout(s.r1Context(), 15*time.Second)
		if err := s.runR1Notifications(ctx); err != nil {
			slog.Warn("R1 exhaustion notifications remain pending")
		}
		cancel()
		select {
		case <-s.stopChan:
			return
		case <-ticker.C:
		}
	}
}

// Startup-only; queue identity prevents mixing unrelated allocator/database
// profiles. The existing R1 loop remains the sole background loop.
func (s *Scheduler) SetR1Benefits(r *v1candidate.BenefitRuntime) error {
	if s.r1VPN == nil || s.r1Benefits != nil || r == nil || !r.OwnsQueue(s.r1Queue) {
		return errors.New("r1_benefit_profile_required")
	}
	s.r1Benefits = r
	return nil
}

// Startup-only bindings; keep the existing single scheduler loop.
func (s *Scheduler) SetR1Recovery(w *v1candidate.RecoveryWorker) error {
	if s.r1VPN == nil || s.r1Recovery || w == nil || !w.OwnsQueue(s.r1Queue) {
		return errors.New("coherent_r1_recovery_required")
	}
	s.r1VPN = w.Tick
	s.r1Recovery = true
	return nil
}
func (s *Scheduler) SetR1Notifications(run func(context.Context) error) error {
	if s.r1VPN == nil || s.r1Notifications != nil || run == nil {
		return errors.New("r1_notification_profile_required")
	}
	s.r1Notifications = run
	return nil
}

// An unconfigured R1 source profile may catch up local rights, but must not
// perform native work without the admission-gated recovery binding.
func (s *Scheduler) SetR1SourceOnly(p *v1candidate.TransitionProcessor) error {
	if s.r1VPN == nil || s.r1Recovery || p == nil || !p.OwnsQueue(s.r1Queue) {
		return errors.New("r1_source_only_profile_required")
	}
	s.r1VPN = func(ctx context.Context) error { _, _, err := p.CatchUp(ctx, 50, 4); return err }
	return nil
}

// SetR1SourceFence binds the restricted startup's primary recovery fence around
// LOCAL source catch-up only. Never wrap native queue claims with a shared lock:
// those acquire exclusive policy locks and must use RestoreVPNDriver instead.
func (s *Scheduler) SetR1SourceFence(p *v1candidate.TransitionProcessor, fence func(context.Context, func(context.Context) error) error) error {
	if fence == nil || s.r1VPN == nil || s.r1Started || s.r1Recovery || s.r1Benefits != nil || s.r1Notifications != nil || s.r1RestoreCheck != nil {
		return errors.New("r1_source_fence_required")
	}
	if err := s.SetR1SourceOnly(p); err != nil {
		return err
	}
	apply := s.r1VPN
	s.r1VPN = func(ctx context.Context) error { return fence(ctx, apply) }
	return nil
}

func (s *Scheduler) SetR1Quota(w *v1candidate.QuotaRuntime) error {
	if s.r1Started || s.r1Quota != nil || w == nil || !w.OwnsQueue(s.r1Queue) {
		return errors.New("r1_quota_profile_required")
	}
	s.r1Quota = func(ctx context.Context) error {
		return w.Run(actor.WithContext(ctx, actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: v1candidate.QuotaRuntimeWorker}))
	}
	return nil
}
