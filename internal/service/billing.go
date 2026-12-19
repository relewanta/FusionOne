package service

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/repository"
)

type BillingService struct {
	repo    *repository.Repository
	vpn     IVPNService
	pricing IPricingService
}

func NewBillingService(repo *repository.Repository, vpn IVPNService, pricing IPricingService) *BillingService {
	return &BillingService{repo: repo, vpn: vpn, pricing: pricing}
}

func (s *BillingService) CreateSubscriptionInvoice(ctx context.Context, payManager *payment.Manager, userID uuid.UUID, tgUsername, botUsername string, tariffID uuid.UUID) (*CheckoutResult, error) {
	return s.CreateSubscriptionInvoiceForDevices(ctx, payManager, userID, tgUsername, botUsername, tariffID, 0)
}

func (s *BillingService) CreateSubscriptionInvoiceForDevices(ctx context.Context, payManager *payment.Manager, userID uuid.UUID, tgUsername, botUsername string, tariffID uuid.UUID, devices int) (*CheckoutResult, error) {
	tariff, err := s.repo.Tariff.GetByID(ctx, tariffID)
	if err != nil || !tariff.IsActive {
		return nil, ErrTariffNotFound
	}

	var (
		finalPrice     float64
		devicesToRenew int
	)
	if devices > 0 {
		finalPrice, devicesToRenew, err = s.pricing.CalculatePriceForDevices(ctx, userID, tariff, devices)
	} else {
		finalPrice, devicesToRenew, err = s.pricing.CalculateRenewalPrice(ctx, userID, tariff)
	}
	if err != nil {
		return nil, err
	}

	provider := payManager.Default()
	if provider == nil {
		return nil, fmt.Errorf("платежный провайдер не настроен")
	}

	req := payment.InvoiceRequest{
		Amount:      finalPrice,
		Description: "Оплата подписки: " + tariff.Name,
		UserID:      userID.String(),
		UserName:    tgUsername,
		BotName:     botUsername,
		ReturnURL:   checkoutReturnURL(botUsername, ""),
	}

	targetData := fmt.Sprintf("%s|%d", tariffID, devicesToRenew)
	res, errPay := durableInvoice(ctx, s.repo, provider, userID, targetData, req, tariff, func(tx *repository.Repository, res payment.InvoiceResponse) error {
		return tx.CreatePaymentSnapshot(ctx, res.TransactionID, userID, finalPrice, targetData, tariff, provider.ID())
	})
	if errPay != nil {
		return nil, errPay
	}

	return &CheckoutResult{TransactionID: res.TransactionID, TariffName: tariff.Name, FinalPrice: res.Amount, PayURL: res.PayURL}, nil
}

func (s *BillingService) CreateDeviceInvoice(ctx context.Context, payManager *payment.Manager, userID uuid.UUID, tgUsername, botUsername string) (*DeviceCheckoutResult, error) {
	price, err := s.pricing.CalculateDeviceAddPrice(ctx, userID)
	if err != nil {
		return nil, err
	}

	provider := payManager.Default()
	if provider == nil {
		return nil, fmt.Errorf("платежный провайдер не настроен")
	}
	req := payment.InvoiceRequest{
		Amount:      price,
		Description: "Дополнительное устройство",
		UserID:      userID.String(),
		UserName:    tgUsername,
		BotName:     botUsername,
		ReturnURL:   checkoutReturnURL(botUsername, ""),
	}

	res, errPay := durableInvoice(ctx, s.repo, provider, userID, "buy_device", req, req, func(tx *repository.Repository, res payment.InvoiceResponse) error {
		return tx.CreateDevicePayment(ctx, res.TransactionID, userID, price, provider.ID())
	})
	if errPay != nil {
		return nil, errPay
	}

	return &DeviceCheckoutResult{TransactionID: res.TransactionID, Price: price, PayURL: res.PayURL}, nil
}

func (s *BillingService) ExecuteSubscriptionPurchase(ctx context.Context, txID string, userID uuid.UUID, tariffID uuid.UUID, devicesCount int) error {
	var needsProvisioning bool

	err := s.repo.WithTx(ctx, func(txRepo *repository.Repository) error {
		paymentData, err := txRepo.Payment.GetByTransactionIDForUpdate(ctx, txID)
		if err != nil {
			return err
		}
		if paymentData.UserID != userID || paymentData.TargetTariff != fmt.Sprintf("%s|%d", tariffID, devicesCount) {
			return fmt.Errorf("платеж не соответствует владельцу или заказу")
		}
		if paymentData.Status == "fulfilled" || paymentData.Status == "provisioning" {
			needsProvisioning = (paymentData.Status == "provisioning")
			return nil
		}
		if paymentData.Status != "paid" {
			return fmt.Errorf("платеж еще не подтвержден")
		}

		tariff := paymentData.OrderSnapshot
		if tariff == nil {
			return fmt.Errorf("в заказе отсутствуют сохранённые условия покупки")
		}
		if tariff.ID != tariffID || tariff.DurationDays <= 0 || devicesCount <= 0 {
			return fmt.Errorf("некорректные условия покупки")
		}

		u, err := txRepo.User.GetUserForUpdate(ctx, userID)
		if err != nil {
			return err
		}

		// Вычисляем новую абсолютную дату ВНУТРИ транзакции БД
		now := time.Now().UTC()
		newExpire := now.AddDate(0, 0, tariff.DurationDays)
		if u.ExpireAt.Valid && u.ExpireAt.Time.After(now) {
			newExpire = u.ExpireAt.Time.AddDate(0, 0, tariff.DurationDays)
		}

		if err := txRepo.User.UpdateExpireAt(ctx, userID, newExpire); err != nil {
			return err
		}
		if err := txRepo.SetEntitledSquads(ctx, userID, tariff.SquadUUIDs); err != nil {
			return err
		}
		if err := txRepo.User.SetTariff(ctx, userID, tariffID); err != nil {
			return err
		}
		if err := txRepo.User.SetDevicesCount(ctx, userID, devicesCount); err != nil {
			return err
		}

		if err := txRepo.Payment.UpdateStatus(ctx, txID, "provisioning"); err != nil {
			return err
		}
		needsProvisioning = true
		return nil
	})

	if err != nil || !needsProvisioning {
		return err
	}

	// Выполняем сетевой запрос к VPN ПОСЛЕ коммита транзакции
	if err := s.vpn.SyncSubscription(ctx, userID); err != nil {
		slog.Error("Failed to sync subscription to VPN", "user", userID, "err", err)
		return fmt.Errorf("ошибка активации в панели: %w", err)
	}

	if err := s.repo.Payment.MarkFulfilled(ctx, txID); err != nil {
		slog.Error("MarkFulfilled failed", "txID", txID, "err", err)
		return err
	}

	_ = s.repo.User.LogAction(ctx, userID, "buy_tariff", "Оплачен тариф")
	return nil
}

func (s *BillingService) ExecuteDevicePurchase(ctx context.Context, txID string, userID uuid.UUID) error {
	var needsProvisioning bool

	err := s.repo.WithTx(ctx, func(txRepo *repository.Repository) error {
		paymentData, err := txRepo.Payment.GetByTransactionIDForUpdate(ctx, txID)
		if err != nil {
			return err
		}
		if paymentData.UserID != userID || paymentData.TargetTariff != "buy_device" {
			return fmt.Errorf("платеж не соответствует владельцу или заказу")
		}
		if paymentData.Status == "fulfilled" || paymentData.Status == "provisioning" {
			needsProvisioning = (paymentData.Status == "provisioning")
			return nil
		}
		if paymentData.Status != "paid" {
			return fmt.Errorf("платеж еще не подтвержден")
		}

		u, err := txRepo.User.GetUserForUpdate(ctx, userID)
		if err != nil {
			return err
		}

		if u.DevicesCount >= MaxDevicesPerSubscription {
			return ErrInvalidDevices
		}
		if err := txRepo.User.SetDevicesCount(ctx, userID, u.DevicesCount+1); err != nil {
			return err
		}

		if err := txRepo.Payment.UpdateStatus(ctx, txID, "provisioning"); err != nil {
			return err
		}
		needsProvisioning = true
		return nil
	})

	if err != nil || !needsProvisioning {
		return err
	}

	if err := s.vpn.SyncDeviceCount(ctx, userID); err != nil {
		slog.Error("Failed to sync device count to VPN", "user", userID, "err", err)
		return err
	}

	if err := s.repo.Payment.MarkFulfilled(ctx, txID); err != nil {
		slog.Error("MarkFulfilled failed", "txID", txID, "err", err)
		return err
	}

	_ = s.repo.User.LogAction(ctx, userID, "buy_device", "Куплено дополнительное устройство")
	return nil
}
