package service

import (
	"remnawave-fusion/internal/auth"
	"time"
)

type TelegramUser = auth.TelegramUser

func (s *AuthService) ValidateTelegramWebAppData(raw, botToken string) (*TelegramUser, error) {
	now := time.Now
	if s.telegramNow != nil {
		now = s.telegramNow
	}
	return auth.ValidateTelegramAssertion(raw, botToken, now(), s.telegramExchangeTTL, "")
}
