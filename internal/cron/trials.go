package cron

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/repository"
)

func (s *Scheduler) trialLoop() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	var requests <-chan struct{}
	if s.services != nil && s.services.Onboarding != nil {
		requests = s.services.Onboarding.TrialRequests()
	}
	// Also recover already queued work immediately after a process restart.
	for {
		for s.activateInitialTrial() {
			select {
			case <-s.stopChan:
				return
			default:
			}
		}
		select {
		case <-s.stopChan:
			return
		case <-requests:
		case <-ticker.C:
		}
	}
}

func (s *Scheduler) activateInitialTrial() bool {
	if s.repo == nil || s.services == nil || s.services.Benefit == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	id, _, err := s.repo.ClaimInitialBenefit(ctx)
	if err != nil {
		slog.Warn("Could not claim initial benefit", "error", err)
		return false
	}
	if id == uuid.Nil {
		return false
	}
	err = s.services.Benefit.GrantInitialBenefit(ctx, id)
	if err == nil {
		err = s.repo.FinishInitialBenefit(ctx, id)
	}
	if err != nil {
		failureCtx, failureCancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		reason, code := "Не удалось активировать пробный доступ; проверьте журнал backend", "activation"
		var configuration *repository.TrialConfigurationError
		if errors.As(err, &configuration) {
			reason = configuration.Error()
			code = "configuration"
		}
		_ = s.repo.FailInitialBenefit(failureCtx, id, reason, code)
		failureCancel()
		slog.Warn("Initial benefit pending", "user_id", id, "error", err)
	}
	return true
}
