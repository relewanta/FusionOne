package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/utils"
)

// CanonicalPromos returns an exact reward from the durable redemption journal.
// It must not call a remote writer or expose a rollback-on-timeout path.
type CanonicalPromos interface {
	RedeemReward(context.Context, uuid.UUID, string) (string, int64, string, error)
}

type UserService struct {
	r1Promos CanonicalPromos
	cfg      *config.Config
	repo     *repository.Repository
	vpn      IVPNService
	unified  *UnifiedSubscriptionService
}

func NewUserService(cfg *config.Config, repo *repository.Repository, vpn IVPNService) *UserService {
	return &UserService{cfg: cfg, repo: repo, vpn: vpn}
}

// WithR1Promos creates a startup-bound copy; the original service is unchanged.
func (s *UserService) WithR1Promos(port CanonicalPromos) (*UserService, error) {
	if s == nil || port == nil {
		return nil, errors.New("r1_promo_port_required")
	}
	copy := *s
	copy.r1Promos = port
	return &copy, nil
}

func (s *UserService) buildProfileView(ctx context.Context, u *repository.User) *ProfileView {
	hasActiveVPN := u.IsActive && u.ExpireAt.Valid && u.ExpireAt.Time.After(time.Now().UTC())
	daysLeft := 0
	if hasActiveVPN {
		daysLeft = int(math.Ceil(time.Until(u.ExpireAt.Time).Hours() / 24.0))
		if daysLeft < 1 {
			daysLeft = 1
		}
	}

	hasBought := u.TariffID.Valid

	statusText := "⛔️ Не активна"
	if hasActiveVPN {
		statusText = fmt.Sprintf("✅ Активна (%s)", utils.FormatDaysLeft(daysLeft))
	}

	discountText := ""
	if u.ActiveDiscount > 0 {
		discountText = fmt.Sprintf("\n🎟 <b>Скидка:</b> %d%%", u.ActiveDiscount)
	}

	devicesText := fmt.Sprintf("\n📱 <b>Устройств:</b> %d", u.DevicesCount)

	tariffIDStr := ""
	if u.TariffID.Valid {
		tariffIDStr = u.TariffID.UUID.String()
	}

	var expireAtStr string
	if u.ExpireAt.Valid {
		expireAtStr = u.ExpireAt.Time.Format(time.RFC3339)
	}

	userDTO := UserDTO{
		ID:                   u.ID.String(),
		Email:                u.Email.String,
		TgUsername:           u.TgUsername,
		SubscriptionURL:      u.SubscriptionURL,
		ExpireAt:             expireAtStr, // ДОБАВЛЕНО
		IsActive:             u.IsActive,
		DevicesCount:         u.DevicesCount,
		AgreementsAccepted:   u.AgreementsAccepted,
		OnboardingCompleted:  u.OnboardingCompleted,
		HasTelegram:          u.TelegramID.Valid,
		TariffID:             tariffIDStr,
		ActiveDiscount:       u.ActiveDiscount,
		ScheduledDeviceLimit: u.ScheduledDeviceLimit,
	}

	return &ProfileView{
		User:         userDTO,
		DaysLeft:     daysLeft,
		DiscountText: discountText,
		StatusText:   statusText,
		DevicesText:  devicesText,
		HasActiveVPN: hasActiveVPN,
		HasBought:    hasBought,
	}
}

func (s *UserService) GetProfileView(ctx context.Context, userID uuid.UUID) (*ProfileView, error) {
	u, err := s.repo.User.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if s.unified != nil && u.SubscriptionURL != "" && s.cfg.UserDomain != "" {
		link, err := s.unified.ProfileURL(ctx, u)
		if err != nil {
			return nil, err
		}
		u.SubscriptionURL = link
	}
	view := s.buildProfileView(ctx, u)
	if u.ActiveDiscount > 0 {
		d, err := s.repo.PromoDiscount(ctx, userID, false)
		if err != nil {
			return nil, err
		}
		view.User.ActiveDiscount = d.Percent
		view.User.DiscountTariffIDs = d.TariffIDs
		view.User.ActivePromoCode = d.Code
		view.User.DiscountReserved = d.Reserved
		if d.Percent == 0 {
			view.DiscountText = ""
		} else if len(d.TariffIDs) > 0 {
			view.DiscountText = fmt.Sprintf("\n🎟 <b>Скидка:</b> %d%% на выбранные тарифы, на одну оплату", d.Percent)
		} else {
			view.DiscountText = fmt.Sprintf("\n🎟 <b>Скидка:</b> %d%% на одну оплату", d.Percent)
		}
	}
	return view, nil
}

func (s *UserService) GetSettings(ctx context.Context) repository.AppSettings {
	return repository.GetSettings(s.repo.Settings, s.cfg)
}

func (s *UserService) ActivatePromo(ctx context.Context, userID uuid.UUID, rawCode string) (*PromoResult, string, error) {
	if s.r1Promos != nil {
		kind, reward, ref, err := s.r1Promos.RedeemReward(ctx, userID, rawCode)
		if err != nil {
			return nil, "bot.other.promo_err", err
		}
		if (kind != "days" && kind != "discount") || reward <= 0 || reward > int64(math.MaxInt) {
			return nil, "bot.other.promo_err", errors.New("invalid_canonical_promo_reward")
		}
		return &PromoResult{Type: PromoResultType(kind), Value: int(reward), GrantRef: ref}, "", nil
	}

	code := strings.ToUpper(strings.TrimSpace(rawCode))
	var userMsgKey string
	var pType string
	var val float64
	var originalExpire sql.NullTime
	var grantedExpire time.Time

	err := s.repo.WithTx(ctx, func(txRepo *repository.Repository) error {
		promo, err := txRepo.Promocode.GetForUpdate(ctx, code)
		if err != nil {
			if err == sql.ErrNoRows {
				userMsgKey = "bot.other.promo_not_found"
			} else {
				userMsgKey = "❌ Ошибка базы данных"
			}
			return err
		}

		if promo.ExpiresAt.Valid && time.Now().UTC().After(promo.ExpiresAt.Time) {
			userMsgKey = "bot.other.promo_expired"
			return fmt.Errorf("promo expired")
		}

		if promo.CurrentUses >= promo.MaxUses {
			userMsgKey = "bot.other.promo_limit"
			return fmt.Errorf("promo limit reached")
		}

		used, err := txRepo.Promocode.IsUsedByUser(ctx, userID, code)
		if err != nil {
			userMsgKey = "❌ Ошибка базы данных"
			return err
		}
		if used {
			userMsgKey = "bot.other.promo_used"
			return fmt.Errorf("promo used")
		}

		if promo.OnlyNew {
			u, err := txRepo.User.GetUserForUpdate(ctx, userID)
			if err != nil {
				return err
			}
			eligible, err := txRepo.NewPromoCustomer(ctx, userID)
			if err != nil {
				return err
			}
			if u.TariffID.Valid || !eligible {
				userMsgKey = "bot.other.promo_new_only"
				return fmt.Errorf("promo new only")
			}
		}
		if promo.PromoType == "discount" {
			if err := txRepo.GrantPromoDiscount(ctx, userID, code, int(promo.RewardValue), promo.TariffIDs); err != nil {
				userMsgKey = "bot.other.promo_err"
				if errors.Is(err, repository.ErrActivePromoExists) {
					userMsgKey = "Сначала используйте уже активированный промокод. Скидки не суммируются."
				}
				return err
			}
		}

		pType, val, err = txRepo.Promocode.IncrementAndGetReward(ctx, code)
		if err != nil {
			userMsgKey = "bot.other.promo_err"
			return err
		}

		if err := txRepo.Promocode.RecordUserUsage(ctx, userID, code); err != nil {
			userMsgKey = "bot.other.promo_err"
			return err
		}

		if pType == "discount" {
			// The grant was assigned atomically above; it is consumed only by its paid invoice.
		} else if pType == "days" {
			u, err := txRepo.User.GetUserForUpdate(ctx, userID)
			if err != nil {
				return err
			}
			originalExpire = u.ExpireAt
			now := time.Now().UTC()
			newExpire := now.AddDate(0, 0, int(val))
			if u.ExpireAt.Valid && u.ExpireAt.Time.After(now) {
				newExpire = u.ExpireAt.Time.AddDate(0, 0, int(val))
			}
			grantedExpire = newExpire
			if err := txRepo.User.UpdateExpireAt(ctx, userID, newExpire); err != nil {
				userMsgKey = "bot.other.promo_err"
				return err
			}
		} else {
			userMsgKey = "bot.other.promo_err"
			return fmt.Errorf("unsupported promo type: %s", pType)
		}

		return nil
	})

	if err != nil {
		return nil, userMsgKey, err
	}

	if pType == "days" {
		if err := s.vpn.SyncSubscription(ctx, userID); err != nil {
			if rollbackErr := s.repo.RollbackPromoGrant(ctx, userID, code, originalExpire, grantedExpire); rollbackErr != nil {
				return nil, "bot.other.promo_err", fmt.Errorf("%w; %v", err, rollbackErr)
			}
			return nil, "bot.other.promo_err", err
		}
	}

	_ = s.repo.User.LogAction(ctx, userID, "promo_used", "Активирован промокод: "+code)

	resType := PromoTypeDays
	if pType == "discount" {
		resType = PromoTypeDiscount
	}

	return &PromoResult{
		Type:  resType,
		Value: int(val),
	}, "", nil
}
