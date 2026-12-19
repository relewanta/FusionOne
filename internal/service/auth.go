package service

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"time"

	"github.com/redis/go-redis/v9"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/state"
)

// Атомарный скрипт для безопасной проверки OTP-кода (защита от race condition и brute force)
var verifyOTPScript = redis.NewScript(`
local otpKey = KEYS[1]
local attemptsKey = KEYS[2]
local code = ARGV[1]

local attempts = tonumber(redis.call('GET', attemptsKey) or '0')
if attempts >= 3 then
    redis.call('DEL', otpKey, attemptsKey)
    return -1
end

local val = redis.call('GET', otpKey)
if not val then
    return -2
end

if val == code then
    redis.call('DEL', otpKey, attemptsKey)
    return 1
end

attempts = redis.call('INCR', attemptsKey)
redis.call('EXPIRE', attemptsKey, 600)

if tonumber(attempts) >= 3 then
    redis.call('DEL', otpKey, attemptsKey)
    return -1
end

return 0
`)

// OTPDelivery is the only channel capability required by authentication.
type OTPDelivery interface {
	SendOTP(context.Context, string, string) error
}

type AuthService struct {
	telegramNow         func() time.Time
	telegramExchangeTTL time.Duration
	repo                *repository.Repository
	state               *state.Manager
	notif               OTPDelivery
	fraud               IFraudService
}

func NewAuthService(repo *repository.Repository, state *state.Manager, notif OTPDelivery, fraud IFraudService) *AuthService {
	return &AuthService{repo: repo, state: state, notif: notif, fraud: fraud}
}

func (s *AuthService) SendOTP(ctx context.Context, email string) error {
	n, _ := rand.Int(rand.Reader, big.NewInt(1000000))
	code := fmt.Sprintf("%06d", n.Int64())

	err := s.state.Client().Set(ctx, "otp:"+email, code, 10*time.Minute).Err()
	if err != nil {
		return err
	}

	return s.notif.SendOTP(ctx, email, code)
}

func (s *AuthService) VerifyOTP(ctx context.Context, email, code string) (bool, error) {
	return s.verifyOTPKeys(ctx, email, code, "otp:"+email, "otp_attempts:"+email)
}

func (s *AuthService) verifyOTPKeys(ctx context.Context, email, code, otpKey, attemptsKey string) (bool, error) {
	if s.state == nil || s.state.Client() == nil {
		return false, fmt.Errorf("внутренняя ошибка сервиса состояний")
	}

	res, err := verifyOTPScript.Run(ctx, s.state.Client(), []string{otpKey, attemptsKey}, code).Int()
	if err != nil {
		return false, fmt.Errorf("ошибка проверки кода")
	}

	if res == 1 {
		return true, nil // Успех
	}

	if res == -1 {
		if s.repo != nil && s.fraud != nil {
			if u, err := s.repo.User.GetByEmail(ctx, email); err == nil && u != nil {
				_ = s.fraud.LogSuspiciousActivity(ctx, u.ID, "otp_bruteforce", "3 неудачных попытки ввода OTP кода", 30)
			}
		}
		return false, fmt.Errorf("слишком много неудачных попыток. Запросите новый код")
	}

	if res == -2 {
		return false, fmt.Errorf("неверный или устаревший код")
	}

	return false, fmt.Errorf("неверный код")
}

// Trusted server construction only; neither the request nor Telegram payload
// chooses TTL or the clock. Missing policy fails closed during validation.
func NewTelegramAuthService(repo *repository.Repository, state *state.Manager, notif OTPDelivery, fraud IFraudService, ttl time.Duration, clock func() time.Time) *AuthService {
	s := NewAuthService(repo, state, notif, fraud)
	s.telegramExchangeTTL = ttl
	s.telegramNow = clock
	return s
}
