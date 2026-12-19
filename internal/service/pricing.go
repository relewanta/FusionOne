package service

import (
	"context"
	"math"
	"time"

	"github.com/google/uuid"
	domainBilling "remnawave-fusion/internal/domain/billing"
	"remnawave-fusion/internal/repository"
)

type PricingService struct {
	repo *repository.Repository
}

func NewPricingService(repo *repository.Repository) *PricingService {
	return &PricingService{repo: repo}
}

func (s *PricingService) CalculateRenewalPrice(ctx context.Context, userID uuid.UUID, tariff *repository.Tariff) (float64, int, error) {
	u, err := s.repo.User.GetByID(ctx, userID)
	if err != nil {
		return 0, 0, err
	}

	devicesToRenew := u.DevicesCount
	if u.ScheduledDeviceLimit > 0 {
		devicesToRenew = u.ScheduledDeviceLimit
	}
	discount, err := s.discountForTariff(ctx, u, tariff.ID)
	if err != nil {
		return 0, 0, err
	}
	quote := subscriptionQuote(tariff, devicesToRenew, discount)
	return quote.Amount, quote.Devices, nil
}

// MaxDevicesPerSubscription — верхняя граница слайдера устройств в Mini App.
// Контракт frontend: features/billing/model/pricing.js и общий набор testdata/subscription-quotes.json.
const MaxDevicesPerSubscription = domainBilling.MaxDevices

// CalculatePriceForDevices считает цену подписки для явно выбранного числа устройств.
// Возвращает итоговую цену и фактическое число устройств (не меньше included_devices тарифа).
func (s *PricingService) CalculatePriceForDevices(ctx context.Context, userID uuid.UUID, tariff *repository.Tariff, devices int) (float64, int, error) {
	if devices < 1 || devices > MaxDevicesPerSubscription {
		return 0, 0, ErrInvalidDevices
	}

	u, err := s.repo.User.GetByID(ctx, userID)
	if err != nil {
		return 0, 0, err
	}

	discount, err := s.discountForTariff(ctx, u, tariff.ID)
	if err != nil {
		return 0, 0, err
	}
	quote := subscriptionQuote(tariff, devices, discount)
	return quote.Amount, quote.Devices, nil
}

func (s *PricingService) CalculateDeviceAddPrice(ctx context.Context, userID uuid.UUID) (float64, error) {
	u, err := s.repo.User.GetByID(ctx, userID)
	if err != nil {
		return 0, err
	}

	if u.DevicesCount >= MaxDevicesPerSubscription {
		return 0, ErrInvalidDevices
	}
	if !u.ExpireAt.Valid || u.ExpireAt.Time.Before(time.Now().UTC()) {
		return 0, ErrActiveSubRequired
	}
	if !u.TariffID.Valid {
		return 0, ErrPaidTariffRequired
	}

	tariff, err := s.repo.Tariff.GetByID(ctx, u.TariffID.UUID)
	if err != nil {
		return 0, err
	}

	// Округление вверх для корректного пропорционального расчета
	daysLeft := int(math.Ceil(time.Until(u.ExpireAt.Time).Hours() / 24.0))
	if daysLeft < 1 {
		daysLeft = 1
	}

	price := (tariff.ExtraDevicePrice / float64(tariff.DurationDays)) * float64(daysLeft)
	return math.Round(price*100) / 100, nil
}

func subscriptionQuote(tariff *repository.Tariff, devices, discount int) domainBilling.Quote {
	return domainBilling.SubscriptionQuote(domainBilling.Plan{Price: tariff.Price, IncludedDevices: tariff.IncludedDevices, ExtraDevicePrice: tariff.ExtraDevicePrice}, devices, discount)
}

func (s *PricingService) discountForTariff(ctx context.Context, u *repository.User, tariff uuid.UUID) (int, error) {
	if u.ActiveDiscount <= 0 {
		return 0, nil
	}
	d, err := s.repo.PromoDiscount(ctx, u.ID, false)
	if err != nil {
		return 0, err
	}
	return d.ForTariff(tariff), nil
}
