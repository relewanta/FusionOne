package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/google/uuid"

	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
)

// CanonicalVPNProjection only refreshes the durable canonical desired state.
// A nil error means queued, never a terminal native enforcement acknowledgement.
type CanonicalVPNProjection interface {
	ReconcileEntitlement(context.Context, uuid.UUID) error
}
type VPNService struct {
	r1        CanonicalVPNProjection
	cfg       *config.Config
	repo      *repository.Repository
	remClient *remapi.ClientExt
	bypass    IBypassService
}

func NewVPNService(cfg *config.Config, repo *repository.Repository, remClient *remapi.ClientExt) *VPNService {
	return &VPNService{cfg: cfg, repo: repo, remClient: remClient}
}

// NewR1VPNService has no SDK client or legacy metadata/commercial writer.
func NewR1VPNService(port CanonicalVPNProjection) (*VPNService, error) {
	if port == nil {
		return nil, fmt.Errorf("r1_vpn_projection_required")
	}
	return &VPNService{r1: port}, nil
}

func (s *VPNService) getSquadsForUser(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	frozen, err := s.repo.EntitledSquads(ctx, userID)
	if err != nil {
		return nil, err
	}
	var raw []string
	if frozen != nil {
		raw = frozen
	} else {
		u, err := s.repo.User.GetByID(ctx, userID)
		if err != nil {
			return nil, err
		}
		if u.TariffID.Valid {
			tariff, err := s.repo.Tariff.GetByID(ctx, u.TariffID.UUID)
			if err != nil {
				return nil, err
			}
			raw = tariff.SquadUUIDs
		} else {
			st, err := repository.LoadSettings(ctx, s.repo.Settings, s.cfg)
			if err != nil {
				return nil, err
			}
			return s.repo.TrialSquads(ctx, st.TrialTariffID)
		}
	}
	result := make([]uuid.UUID, 0, len(raw))
	for _, value := range raw {
		id, err := uuid.Parse(value)
		if err != nil {
			return nil, fmt.Errorf("неверная группа серверов подписки: %w", err)
		}
		result = append(result, id)
	}
	return result, nil
}

// Serialize remote writes per account across processes. Always reload committed
// entitlements after acquiring the lock, so an older projection cannot win.
func (s *VPNService) SyncDeviceCount(ctx context.Context, userID uuid.UUID) error {
	return s.SyncSubscription(ctx, userID)
}

func (s *VPNService) SyncSubscription(ctx context.Context, userID uuid.UUID) error {
	if s.r1 != nil {
		return s.r1.ReconcileEntitlement(ctx, userID)
	}
	if s.remClient == nil {
		return fmt.Errorf("VPN панель не настроена")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err := s.repo.WithOperationLock(ctx, "vpn:"+userID.String(), func(operationCtx context.Context) error {
		ctx := operationCtx
		u, err := s.repo.User.GetByID(ctx, userID)
		if err != nil {
			return err
		}
		expiry := time.Now().UTC()
		if u.ExpireAt.Valid {
			expiry = u.ExpireAt.Time
		}
		devices := max(1, u.DevicesCount)
		squads, err := s.getSquadsForUser(ctx, userID)
		if err != nil {
			return err
		}
		if len(squads) == 0 {
			return fmt.Errorf("для подписки не настроены серверы")
		}
		if s.bypass != nil {
			if err := s.bypass.ValidateDirectSquads(ctx, squads); err != nil {
				return err
			}
		}
		// Stable remote identity makes retry after an unknown create outcome safe.
		username := u.VPNUsername
		if username == "" {
			username = "u_" + strings.ReplaceAll(userID.String(), "-", "")
		}
		mac := hmac.New(sha256.New, []byte(s.cfg.JWTUserSecret))
		mac.Write([]byte("fusion-primary:" + userID.String()))
		shortID := hex.EncodeToString(mac.Sum(nil))[:16]
		response, err := s.remClient.Users().GetUserByUsername(ctx, username)
		if err != nil {
			return fmt.Errorf("проверка VPN аккаунта: %w", err)
		}
		var remote *remapi.UserResponse
		switch v := response.(type) {
		case *remapi.UserResponse:
			remote = v
			if v.Response.ShortUuid != "" {
				shortID = v.Response.ShortUuid
			}
		case *remapi.NotFoundError:
			if u.VPNUsername != "" {
				return fmt.Errorf("VPN аккаунт отсутствует в панели: требуется восстановление")
			}
			created, err := s.remClient.Users().CreateUser(ctx, &remapi.CreateUserBody{Username: username, ExpireAt: expiry, ShortUuid: remapi.NewOptString(shortID), HwidDeviceLimit: remapi.NewOptInt(devices), ActiveInternalSquads: squads})
			if err != nil {
				return fmt.Errorf("создание VPN аккаунта: %w", err)
			}
			var ok bool
			remote, ok = created.(*remapi.UserResponse)
			if !ok {
				return fmt.Errorf("панель не подтвердила создание VPN аккаунта: %T", created)
			}
		default:
			return fmt.Errorf("панель не подтвердила VPN аккаунт: %T", response)
		}
		status := remapi.UpdateUserBodyStatusACTIVE
		if !u.IsActive || !expiry.After(time.Now()) {
			status = remapi.UpdateUserBodyStatusDISABLED
		}
		updated, err := s.remClient.Users().UpdateUser(ctx, &remapi.UpdateUserBody{ID: remapi.NewOptInt(remote.Response.ID), ExpireAt: remapi.NewOptDateTime(expiry), HwidDeviceLimit: remapi.OptNilInt{Value: devices, Set: true}, ActiveInternalSquads: squads, Status: remapi.NewOptUpdateUserBodyStatus(status)})
		if err != nil {
			return fmt.Errorf("обновление VPN аккаунта: %w", err)
		}
		if _, ok := updated.(*remapi.UserResponse); !ok {
			return fmt.Errorf("панель не подтвердила обновление VPN аккаунта: %T", updated)
		}
		// Freeze the exact groups only after the panel has accepted activation.
		// A failed attempt can use a corrected configuration on its next retry.
		if !u.TariffID.Valid {
			frozen, err := s.repo.EntitledSquads(ctx, userID)
			if err != nil {
				return err
			}
			if frozen == nil {
				ids := make([]string, 0, len(squads))
				for _, id := range squads {
					ids = append(ids, id.String())
				}
				if err := s.repo.SetTrialEntitledSquads(ctx, userID, ids); err != nil {
					return err
				}
			}
		}
		if u.VPNUsername == "" {
			url := strings.TrimRight(s.cfg.SubBaseURL, "/") + "/" + shortID
			if err := s.repo.User.UpsertVPNUser(ctx, userID, username, url, expiry); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if s.bypass != nil {
		return s.bypass.Sync(ctx, userID)
	}
	return nil
}

func (s *VPNService) Client() *remapi.ClientExt {
	return s.remClient
}
