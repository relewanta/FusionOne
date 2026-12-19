package service

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/state"
)

// Claim the value and its remaining lifetime in one operation. Concurrent
// redemptions cannot both read the same token before either deletes it.
var claimTelegramLink = redis.NewScript(`
local value = redis.call('GET', KEYS[1])
local ttl = redis.call('PTTL', KEYS[1])
if not value or ttl <= 0 then return nil end
redis.call('DEL', KEYS[1])
return {value, ttl}
`)

// Different existing accounts require a separately controlled resolution. No
// expiry/max-device/squad heuristic is permission to merge financial sources.
var ErrAccountLinkConflict = fmt.Errorf("%w. Автоматическое объединение отключено для сохранения подписок, GB и промокодов; обратитесь в поддержку", repository.ErrIdentityConflict)

type AccountLinkService struct {
	restore    RestoreLinkSource
	restoreNow func() time.Time
	repo       *repository.Repository
	state      *state.Manager
	vpn        IVPNService
	fraud      IFraudService
}

func NewAccountLinkService(repo *repository.Repository, state *state.Manager, vpn IVPNService, fraud IFraudService) *AccountLinkService {
	return &AccountLinkService{repo: repo, state: state, vpn: vpn, fraud: fraud}
}

func (s *AccountLinkService) GenerateTelegramLinkToken(ctx context.Context, userID uuid.UUID) (string, error) {
	if userID == uuid.Nil || s.state == nil || s.state.Client() == nil {
		return "", fmt.Errorf("сервис привязки временно недоступен")
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := "link_" + hex.EncodeToString(raw)
	key, epoch, err := s.telegramLinkKey(ctx, token)
	if err != nil {
		return "", err
	}
	err = s.state.Client().Set(ctx, key, userID.String(), 15*time.Minute).Err()
	if err == nil && s.restore != nil {
		err = s.checkLinkEpoch(ctx, epoch)
		if err != nil {
			_ = s.state.Client().Del(ctx, key).Err()
		}
	}
	return token, err
}

func (s *AccountLinkService) lockUsers(ctx context.Context, id1, id2 uuid.UUID) (func(), error) {
	first, second := id1.String(), id2.String()
	if first > second {
		first, second = second, first
	}

	releaseFirst, ok := s.state.Lease(ctx, "merge_lock:"+first, 2*time.Minute)
	if !ok {
		return nil, fmt.Errorf("аккаунт занят другой операцией, подождите")
	}
	releaseSecond, ok := s.state.Lease(ctx, "merge_lock:"+second, 2*time.Minute)
	if !ok {
		releaseFirst()
		return nil, fmt.Errorf("аккаунт занят другой операцией, подождите")
	}
	return func() { releaseSecond(); releaseFirst() }, nil

}

func (s *AccountLinkService) ProcessTelegramLink(ctx context.Context, token string, tgID int64, tgName string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if tgID <= 0 || !strings.HasPrefix(token, "link_") || len(token) > 64 {
		return "", ErrInvalidLinkToken
	}
	if s.state == nil || s.state.Client() == nil {
		return "", fmt.Errorf("сервис привязки временно недоступен")
	}
	started := time.Now()
	key, epoch, err := s.telegramLinkKey(ctx, token)
	if err != nil {
		return "", err
	}
	claimed, err := claimTelegramLink.Run(ctx, s.state.Client(), []string{key}).Slice()
	if errors.Is(err, redis.Nil) {
		return "", ErrInvalidLinkToken
	}
	if err != nil {
		return "", fmt.Errorf("не удалось проверить ссылку привязки: %w", err)
	}
	if len(claimed) != 2 {
		return "", ErrInvalidLinkToken
	}
	primaryUserIDStr, validValue := claimed[0].(string)
	ttl, validTTL := claimed[1].(int64)
	if !validValue || !validTTL || ttl <= 0 {
		return "", ErrInvalidLinkToken
	}

	primaryUserID, err := uuid.Parse(primaryUserIDStr)
	if err != nil || primaryUserID == uuid.Nil {
		return "", ErrInvalidLinkToken
	}
	committed := false
	defer func() {
		if committed {
			return
		}
		if s.restore != nil && s.checkLinkEpoch(context.WithoutCancel(ctx), epoch) != nil {
			return
		}
		remaining := time.Until(started.Add(time.Duration(ttl) * time.Millisecond))
		if remaining <= 0 {
			return
		}
		restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if err := s.state.Client().SetNX(restoreCtx, key, primaryUserIDStr, remaining).Err(); err != nil {
			slog.Warn("Account link token could not be restored after failure")
		}
	}()

	message := ""
	apply := func(bound context.Context) error {
		ctx = bound
		secondaryUser, err := s.repo.User.GetByTelegramID(ctx, tgID)
		if errors.Is(err, sql.ErrNoRows) {
			errLink := s.repo.User.LinkTelegram(ctx, primaryUserID, tgID, tgName)
			if errLink != nil {
				return errLink
			}
			committed = true
			message = "Telegram успешно привязан к вашему аккаунту!"
			return nil
		}
		if err != nil {
			return fmt.Errorf("не удалось проверить аккаунт Telegram: %w", err)
		}

		if secondaryUser.ID == primaryUserID {
			committed = true
			message = "Этот Telegram уже привязан к вашему аккаунту."
			return nil
		}

		return ErrAccountLinkConflict

	}
	if s.restore != nil {
		err = s.restore.WithCurrentEpoch(ctx, epoch, s.restoreNow(), apply)
	} else {
		err = apply(ctx)
	}
	return message, err
}

func (s *AccountLinkService) ProcessEmailLink(ctx context.Context, primaryUserID uuid.UUID, email string) (string, error) {
	if s.restore != nil {
		return "", auth.ErrRestoreSession
	}
	return s.processEmailLink(ctx, primaryUserID, email)
}
func (s *AccountLinkService) processEmailLink(ctx context.Context, primaryUserID uuid.UUID, email string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	secondaryUser, err := s.repo.User.GetByEmail(ctx, email)
	if errors.Is(err, sql.ErrNoRows) {
		errLink := s.repo.User.LinkEmail(ctx, primaryUserID, email)
		if errLink != nil {
			return "", errLink
		}
		return "Email успешно привязан к вашему аккаунту!", nil
	}
	if err != nil {
		return "", fmt.Errorf("не удалось проверить email: %w", err)
	}

	if secondaryUser.ID == primaryUserID {
		return "Этот Email уже привязан к вашему аккаунту.", nil
	}

	return "", ErrAccountLinkConflict
}
