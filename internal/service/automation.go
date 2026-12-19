package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"remnawave-fusion/internal/notifier"
	"remnawave-fusion/internal/repository"
)

type AutomationService struct {
	repo    *repository.Repository
	benefit IBenefitService
	notif   notifier.Notifier
}

func NewAutomationService(repo *repository.Repository, benefit IBenefitService, notif notifier.Notifier) *AutomationService {
	return &AutomationService{
		repo:    repo,
		benefit: benefit,
		notif:   notif,
	}
}

// ProcessAutomations - метод, который будет дергать Cron (раз в час)
func (s *AutomationService) ProcessAutomations(ctx context.Context) error {
	rules, err := s.repo.Automation.GetActiveRules(ctx)
	if err != nil || len(rules) == 0 {
		return err
	}

	for _, rule := range rules {
		if rule.ConditionType == "inactivity_days" {
			users, err := s.repo.Automation.GetEligibleUsersForRule(ctx, rule.ID, rule.ConditionValue, 100)
			if err != nil || len(users) == 0 {
				continue
			}

			for _, userID := range users {
				if err := s.repo.QueueAutomation(ctx, rule.ID, userID); err != nil {
					return err
				}
				if rule.ActionType == "add_days" {
					if err := s.benefit.GrantBenefit(ctx, userID, fmt.Sprintf("automation:%d", rule.ID), rule.Name, rule.ActionValue); err != nil {
						return err
					}
				}
				// Persist notification before recording completion. Unique event key makes retries safe.
				if rule.NotificationText != "" {
					if err := s.repo.QueueNotification(ctx, fmt.Sprintf("automation:%d:%s", rule.ID, userID), userID, rule.NotificationText); err != nil {
						return err
					}
				}
				if err := s.repo.Automation.RecordExecution(ctx, rule.ID, userID); err != nil {
					if errors.Is(err, sql.ErrNoRows) {
						continue
					}
					return err
				}

				slog.Info("Automation rule executed", "rule", rule.Name, "user_id", userID.String())
			}
		}
	}
	return nil
}
