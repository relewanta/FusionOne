package service

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"remnawave-fusion/internal/repository"
)

type FraudService struct {
	repo *repository.Repository
}

func NewFraudService(repo *repository.Repository) *FraudService {
	return &FraudService{repo: repo}
}

// LogSuspiciousActivity начисляет риск-очки аккаунту и оставляет метку в user_logs для администратора
func (s *FraudService) LogSuspiciousActivity(ctx context.Context, userID uuid.UUID, signalType, description string, riskWeight int) error {
	if riskWeight > 0 {
		err := s.repo.User.IncrementFraudScore(ctx, userID, riskWeight)
		if err != nil {
			slog.Error("Failed to increment fraud score", "user_id", userID.String(), "error", err)
		}
	}
	action := "fraud_signal:" + signalType
	return s.repo.User.LogAction(ctx, userID, action, fmt.Sprintf("%s (Risk: +%d)", description, riskWeight))
}
