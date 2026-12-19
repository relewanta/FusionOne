package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
)

type BenefitService struct {
	r1     IBenefitService
	cfg    *config.Config
	repo   *repository.Repository
	vpn    IVPNService
	bypass IBypassService
}

func NewBenefitService(cfg *config.Config, repo *repository.Repository, vpn IVPNService, bypass IBypassService) *BenefitService {
	return &BenefitService{cfg: cfg, repo: repo, vpn: vpn, bypass: bypass}
}

// NewR1BenefitService binds an explicit canonical profile before serving requests.
// It has no legacy repository or remote-sync fallback. Delivery belongs to the
// canonical durable queue, so a delivery timeout cannot revoke a source.
func NewR1BenefitService(port IBenefitService) (*BenefitService, error) {
	if port == nil {
		return nil, errors.New("r1_benefit_port_required")
	}
	return &BenefitService{r1: port}, nil
}

func (s *BenefitService) GrantInitialBenefit(ctx context.Context, userID uuid.UUID) error {
	if s.r1 != nil {
		return s.r1.GrantInitialBenefit(ctx, userID)
	}
	st, err := repository.LoadSettings(ctx, s.repo.Settings, s.cfg)
	if err != nil {
		return err
	}
	if !st.TrialEnabled {
		return s.repo.FinishInitialBenefit(ctx, userID)
	}
	accepted, err := s.repo.HasLegalAcceptance(ctx, userID, st.LegalVersion())
	if err != nil {
		return err
	}
	if !accepted {
		return ErrLegalVersionChanged
	}
	pending, err := s.repo.InitialTrialState(ctx, userID)
	if err != nil {
		return err
	}
	if pending.Status == "" {
		return nil
	}
	if pending.BypassBytes > 0 && s.bypass == nil {
		return ErrBypassUnavailable
	}
	if err := s.repo.ValidateTrialBypass(ctx, pending.BypassBytes); err != nil {
		return err
	}
	if err := s.grantBenefit(ctx, userID, "initial_trial", "Стартовый пробный период", pending.Days, pending.Devices); err != nil {
		return err
	}
	if pending.BypassBytes == 0 {
		return nil
	}
	granted, err := s.repo.GrantInitialTrialBypass(ctx, userID, pending.BypassBytes)
	if err != nil || !granted {
		return err
	}
	// A failed panel write retains the one-off credit; retry synchronizes it without a second grant.
	return s.bypass.Sync(ctx, userID)
}

func (s *BenefitService) GrantBenefit(ctx context.Context, userID uuid.UUID, bType, reason string, days int) error {
	if s.r1 != nil {
		return s.r1.GrantBenefit(ctx, userID, bType, reason, days)
	}
	if bType == "initial_trial" {
		return s.GrantInitialBenefit(ctx, userID)
	}
	return s.grantBenefit(ctx, userID, bType, reason, days, 0)
}
func (s *BenefitService) grantBenefit(ctx context.Context, userID uuid.UUID, bType, reason string, days, trialDevices int) error {
	if days <= 0 {
		return fmt.Errorf("число бонусных дней должно быть положительным")
	}
	var id int
	var original *repository.User
	var newExpire time.Time
	var devices int
	err := s.repo.WithTx(ctx, func(txRepo *repository.Repository) error {
		var err error
		// Serialize expiry calculations for this user across all grant processes.
		original, err = txRepo.User.GetUserForUpdate(ctx, userID)
		if err != nil {
			return err
		}
		if bType == "initial_trial" {
			if original.TariffID.Valid {
				return nil
			}
			paid, err := txRepo.HasPaidAccess(ctx, userID)
			if err != nil {
				return err
			}
			if paid {
				return nil
			}
		}
		id, err = txRepo.Benefit.Grant(ctx, userID, bType, reason, days)
		if err != nil || id == 0 {
			return err
		}
		now := time.Now().UTC()
		base := now
		if original.ExpireAt.Valid && original.ExpireAt.Time.After(now) {
			base = original.ExpireAt.Time
		}
		newExpire = base.AddDate(0, 0, days)
		if err := txRepo.User.UpdateExpireAt(ctx, userID, newExpire); err != nil {
			return err
		}
		devices = original.DevicesCount
		if devices == 0 || trialDevices > 0 {
			devices = 3
			if trialDevices > 0 {
				devices = trialDevices
			}
			if err := txRepo.User.SetDevicesCount(ctx, userID, devices); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if id == 0 {
		if strings.HasPrefix(bType, "automation:") || bType == "initial_trial" {
			return s.vpn.SyncSubscription(ctx, userID)
		}
		return nil
	}

	// The panel client reads committed subscription state, so sync after commit.
	if err := s.vpn.SyncSubscription(ctx, userID); err != nil {
		rollbackCtx, rollbackCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		rollbackErr := s.repo.RevokeBenefitGrant(rollbackCtx, id, original, newExpire, devices)
		rollbackCancel()
		slog.Error("Failed to sync benefit to VPN", "user_id", userID, "error", err, "rollback_error", rollbackErr)
		return fmt.Errorf("ошибка выдачи дней: %w", errors.Join(err, rollbackErr))
	}

	action, description := "benefit_granted", fmt.Sprintf("Выдан бонус (%s): %d дней. Причина: %s", bType, days, reason)
	if bType == "initial_trial" {
		action, description = "initial_trial_granted", fmt.Sprintf("Выдан стартовый бонус: %d дней", days)
	}
	_ = s.repo.User.LogAction(ctx, userID, action, description)
	return nil
}
