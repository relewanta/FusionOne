package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/google/uuid"

	"remnawave-fusion/internal/repository"
)

type DeviceService struct {
	repo      *repository.Repository
	pricing   IPricingService
	remClient *remapi.ClientExt
}

func NewDeviceService(repo *repository.Repository, pricing IPricingService, remClient *remapi.ClientExt) *DeviceService {
	return &DeviceService{repo: repo, pricing: pricing, remClient: remClient}
}

func (s *DeviceService) GetUserDevices(ctx context.Context, userID uuid.UUID) ([]DeviceInfo, int, error) {
	u, err := s.repo.User.GetByID(ctx, userID)
	if err != nil {
		return nil, 0, ErrUserNotFound
	}
	limit := u.DevicesCount
	if limit == 0 {
		// Fallback для тех, кто еще не имеет тарифа
		limit = 3
	}

	if u.VPNUsername == "" {
		return nil, limit, nil
	}
	if s.remClient == nil {
		return nil, limit, fmt.Errorf("VPN панель не настроена")
	}

	userRes, err := s.remClient.Users().GetUserByUsername(ctx, u.VPNUsername)
	if err != nil {
		return nil, limit, fmt.Errorf("список устройств временно недоступен: %w", err)
	}
	remote, ok := userRes.(*remapi.UserResponse)
	if !ok {
		return nil, limit, fmt.Errorf("панель не подтвердила пользователя")
	}
	result, err := s.remClient.HwidUserDevices().GetUserHwidDevices(ctx, remote.Response.ID)
	if err != nil {
		return nil, limit, err
	}
	list, ok := result.(*remapi.HwidDevicesResponse)
	if !ok {
		return nil, limit, fmt.Errorf("панель не вернула устройства")
	}
	devices := []DeviceInfo{}
	for _, dev := range list.Response.Devices {
		devices = append(devices, DeviceInfo{HWID: dev.Hwid, Name: deviceDisplayName(dev.DeviceModel.Or(""), dev.Platform.Or(""), dev.UserAgent.Or(""))})
	}
	return devices, limit, nil

}

func (s *DeviceService) UnbindHWID(ctx context.Context, userID uuid.UUID, hwid string) error {
	devices, _, err := s.GetUserDevices(ctx, userID)
	if err != nil {
		return fmt.Errorf("не удалось получить список устройств: %w", err)
	}

	ownsDevice := false
	for _, d := range devices {
		if d.HWID == hwid {
			ownsDevice = true
			break
		}
	}

	if !ownsDevice {
		return fmt.Errorf("устройство не найдено или не принадлежит вам")
	}

	if s.remClient == nil {
		return fmt.Errorf("VPN панель не настроена")
	}

	u, err := s.repo.User.GetByID(ctx, userID)
	if err != nil {
		return err
	}
	if u.VPNUsername == "" {
		return fmt.Errorf("VPN аккаунт не найден")
	}

	userRes, err := s.remClient.Users().GetUserByUsername(ctx, u.VPNUsername)
	if err != nil {
		return fmt.Errorf("панель временно недоступна: %w", err)
	}
	userResp, ok := userRes.(*remapi.UserResponse)
	if !ok {
		return fmt.Errorf("не удалось получить пользователя из панели")
	}

	if s.repo.Bypass != nil {
		a, e := s.repo.Bypass.Account(ctx, userID, false)
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		if e == nil && a.Provisioned {
			res, e := s.remClient.Users().GetUserByUsername(ctx, a.VPNUsername)
			if e != nil {
				return fmt.Errorf("не удалось отвязать устройство обходного аккаунта")
			}
			remote, ok := res.(*remapi.UserResponse)
			if !ok {
				return fmt.Errorf("обходной аккаунт не найден")
			}
			resDelete, e := s.remClient.HwidUserDevices().DeleteUserHwidDevice(ctx, &remapi.DeleteUserHwidDeviceBody{UserId: remote.Response.ID, Hwid: hwid})
			if e != nil {
				return fmt.Errorf("не удалось отвязать устройство обходного аккаунта")
			}
			switch resDelete.(type) {
			case *remapi.HwidDevicesResponse, *remapi.NotFoundError:
			default:
				return fmt.Errorf("панель отклонила отвязку обходного устройства")
			}
		}
	}
	req := &remapi.DeleteUserHwidDeviceBody{UserId: userResp.Response.ID, Hwid: hwid}
	result, err := s.remClient.HwidUserDevices().DeleteUserHwidDevice(ctx, req)
	if err != nil {
		return err
	}
	switch result.(type) {
	case *remapi.HwidDevicesResponse, *remapi.NotFoundError:
	default:
		return fmt.Errorf("панель не подтвердила отвязку устройства")
	}

	return nil
}

func (s *DeviceService) ScheduleDeviceLimitDecrease(ctx context.Context, userID uuid.UUID, targetLimit int) error {
	u, err := s.repo.User.GetByID(ctx, userID)
	if err != nil {
		return ErrUserNotFound
	}

	if !u.TariffID.Valid {
		return ErrPaidTariffRequired
	}
	tariff, err := s.repo.Tariff.GetByID(ctx, u.TariffID.UUID)
	if err != nil {
		return err
	}

	if targetLimit < tariff.IncludedDevices {
		targetLimit = tariff.IncludedDevices
	}

	if targetLimit >= u.DevicesCount {
		return fmt.Errorf("целевой лимит должен быть меньше текущего")
	}

	return s.repo.User.SetScheduledDeviceLimit(ctx, userID, targetLimit)
}
