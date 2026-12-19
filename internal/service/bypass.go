package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	tele "gopkg.in/telebot.v3"
	"remnawave-fusion/internal/domain/traffic"
	"remnawave-fusion/internal/notifier"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/utils"
)

var ErrBypassUnavailable = errors.New("обходные подключения пока недоступны")

type BypassPanelUser struct {
	ID                           int
	Status, TrafficLimitStrategy string
	LimitBytes                   int64
	ExpireAt                     time.Time
	Devices                      int
	SquadIDs                     []uuid.UUID
	ShortUUID                    string
	UsedBytes, LifetimeBytes     int64
}
type BypassPanelState struct {
	Username, ShortUUID string
	LimitBytes          int64
	ExpireAt            time.Time
	Devices             int
	SquadIDs            []uuid.UUID
	Active              bool
}
type BypassPanel interface {
	User(context.Context, string) (*BypassPanelUser, error)
	Create(context.Context, BypassPanelState) (*BypassPanelUser, error)
	Update(context.Context, int, BypassPanelState) error
	SquadInbounds(context.Context, uuid.UUID) ([]uuid.UUID, error)
}
type BypassView struct {
	Enabled        bool                       `json:"enabled"`
	PurchasedBytes int64                      `json:"purchased_bytes"`
	UsedBytes      int64                      `json:"used_bytes"`
	RemainingBytes int64                      `json:"remaining_bytes"`
	Provisioning   bool                       `json:"provisioning"`
	SyncedAt       *time.Time                 `json:"synced_at,omitempty"`
	Packages       []repository.BypassPackage `json:"packages"`
}
type IBypassService interface {
	View(context.Context, uuid.UUID) (*BypassView, error)
	ValidateDirectSquads(context.Context, []uuid.UUID) error
	SaveConfig(context.Context, repository.BypassConfig) error
	SaveOwnerConfig(context.Context, repository.BypassConfig, string) error
	CreateInvoice(context.Context, *payment.Manager, uuid.UUID, uuid.UUID) (*CheckoutResult, error)
	Fulfill(context.Context, string, uuid.UUID) error
	Sync(context.Context, uuid.UUID) error
	DeliverExhaustionNotifications(context.Context) error
}
type BypassService struct {
	repo      *repository.Repository
	panel     BypassPanel
	notif     notifier.Notifier
	topupURL  string
	returnURL string
}

func NewBypassService(repo *repository.Repository, panel BypassPanel, notifs ...notifier.Notifier) *BypassService {
	s := &BypassService{repo: repo, panel: panel}
	if len(notifs) > 0 {
		s.notif = notifs[0]
	}
	return s
}

func (s *BypassService) ValidateConfig(ctx context.Context, c repository.BypassConfig) error {
	if !c.Enabled {
		return nil
	}
	if s.panel == nil || len(c.SquadIDs) == 0 {
		return ErrBypassUnavailable
	}
	paid := map[uuid.UUID]bool{}
	for _, sq := range c.SquadIDs {
		if sq == uuid.Nil {
			return &BypassConfigValidationError{fmt.Errorf("неверный Squad UUID")}
		}
		inbounds, err := s.panel.SquadInbounds(ctx, sq)
		if err != nil {
			return err
		}
		if len(inbounds) == 0 {
			return &BypassConfigValidationError{fmt.Errorf("обходной squad не содержит inbounds")}
		}
		for _, id := range inbounds {
			paid[id] = true
		}
	}
	tariffs, err := s.repo.Tariff.ListAll(ctx)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, t := range tariffs {
		if t.IsActive && len(t.SquadUUIDs) == 0 {
			return &BypassConfigValidationError{fmt.Errorf("сначала назначьте прямые squads всем активным основным тарифам")}
		}
		for _, raw := range t.SquadUUIDs {
			if seen[raw] {
				continue
			}
			seen[raw] = true
			id, err := uuid.Parse(raw)
			if err != nil {
				return err
			}
			inbounds, err := s.panel.SquadInbounds(ctx, id)
			if err != nil {
				return err
			}
			for _, inbound := range inbounds {
				if paid[inbound] {
					return &BypassConfigValidationError{fmt.Errorf("прямые и обходные squads содержат общий inbound: разделите их в панели")}
				}
			}
		}
	}
	return nil
}

// Also used when editing a main tariff or synchronizing a main account, so a
// later tariff change cannot grant the main UUID access to paid inbounds.
func (s *BypassService) ValidateDirectSquads(ctx context.Context, squads []uuid.UUID) error {
	c, err := s.repo.Bypass.Config(ctx)
	if err != nil || !c.Enabled {
		return err
	}
	if s.panel == nil || len(squads) == 0 {
		return fmt.Errorf("основному тарифу нужны отдельные прямые squads")
	}
	paid := map[uuid.UUID]bool{}
	for _, id := range c.SquadIDs {
		inbounds, err := s.panel.SquadInbounds(ctx, id)
		if err != nil {
			return err
		}
		for _, inbound := range inbounds {
			paid[inbound] = true
		}
	}
	for _, id := range squads {
		inbounds, err := s.panel.SquadInbounds(ctx, id)
		if err != nil {
			return err
		}
		for _, inbound := range inbounds {
			if paid[inbound] {
				return fmt.Errorf("основной тариф не может использовать обходные inbounds")
			}
		}
	}
	return nil
}
func (s *BypassService) SaveConfig(ctx context.Context, c repository.BypassConfig) error {
	if err := s.ValidateConfig(ctx, c); err != nil {
		return err
	}
	return s.repo.WithTx(ctx, func(r *repository.Repository) error {
		if err := r.Bypass.SaveConfig(ctx, c); err != nil {
			return err
		}
		return r.Bypass.MarkAllDirty(ctx)
	})
}
func (s *BypassService) View(ctx context.Context, id uuid.UUID) (*BypassView, error) {
	c, err := s.repo.Bypass.Config(ctx)
	if err != nil {
		return nil, err
	}
	v := &BypassView{Enabled: c.Enabled, Packages: []repository.BypassPackage{}}
	if c.Enabled {
		v.Packages, err = s.repo.Bypass.Packages(ctx, true)
		if err != nil {
			return nil, err
		}
	}
	a, err := s.repo.Bypass.Account(ctx, id, false)
	if errors.Is(err, sql.ErrNoRows) {
		return v, nil
	}
	if err != nil {
		return nil, err
	}
	v.PurchasedBytes = a.PurchasedBytes
	v.UsedBytes = a.UsedBytes
	v.RemainingBytes, err = traffic.Remaining(a.PurchasedBytes, a.UsedBytes)
	if err != nil {
		return nil, err
	}
	v.Provisioning = a.Dirty || !a.Provisioned
	if a.SyncedAt.Valid {
		v.SyncedAt = &a.SyncedAt.Time
	}
	return v, nil
}
func (s *BypassService) CreateInvoice(ctx context.Context, m *payment.Manager, id, packageID uuid.UUID) (*CheckoutResult, error) {
	c, err := s.repo.Bypass.Config(ctx)
	if err != nil {
		return nil, err
	}
	if !c.Enabled {
		return nil, ErrBypassUnavailable
	}
	if err = s.ValidateConfig(ctx, c); err != nil {
		return nil, err
	}
	u, err := s.repo.User.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !u.IsActive || !u.TariffID.Valid || !u.ExpireAt.Valid || !u.ExpireAt.Time.After(time.Now()) {
		return nil, ErrActiveSubRequired
	}
	p, err := s.repo.Bypass.Package(ctx, packageID)
	if err != nil || !p.IsActive || p.Price <= 0 {
		return nil, ErrBypassUnavailable
	}
	if err = p.Validate(); err != nil {
		return nil, err
	}
	if m == nil || m.Default() == nil {
		return nil, fmt.Errorf("платежный провайдер не настроен")
	}
	req := payment.InvoiceRequest{Amount: p.Price, Description: "Трафик обхода: " + p.Name, UserID: id.String(), UserName: u.TgUsername, ReturnURL: s.returnURL}
	res, err := durableInvoice(ctx, s.repo, m.Default(), id, "bypass:"+packageID.String(), req, p, func(tx *repository.Repository, res payment.InvoiceResponse) error {
		return tx.Bypass.CreateInvoice(ctx, res.TransactionID, id, *p, m.Default().ID())
	})
	if err != nil {
		return nil, err
	}

	return &CheckoutResult{TransactionID: res.TransactionID, TariffName: p.Name, FinalPrice: p.Price, PayURL: res.PayURL}, nil
}
func (s *BypassService) Fulfill(ctx context.Context, txID string, id uuid.UUID) error {
	needsSync := false
	err := s.repo.WithTx(ctx, func(r *repository.Repository) error {
		p, err := r.Payment.GetByTransactionIDForUpdate(ctx, txID)
		if err != nil {
			return err
		}
		if p.UserID != id || !strings.HasPrefix(p.TargetTariff, "bypass:") {
			return fmt.Errorf("платёж не соответствует владельцу или пакету")
		}
		if _, err = uuid.Parse(strings.TrimPrefix(p.TargetTariff, "bypass:")); err != nil {
			return err
		}
		if p.Status == "fulfilled" {
			return nil
		}
		if p.Status == "provisioning" {
			needsSync = true
			return nil
		}
		if p.Status != "paid" {
			return fmt.Errorf("платёж ещё не подтверждён")
		}
		bytes, err := r.Bypass.InvoiceBytes(ctx, txID)
		if err != nil {
			return err
		}
		if err = r.Bypass.EnsureAccount(ctx, id, utils.RandString(16)); err != nil {
			return err
		}
		if err = r.Bypass.Grant(ctx, txID, id, bytes); err != nil {
			return err
		}
		if err = r.Payment.UpdateStatus(ctx, txID, "provisioning"); err != nil {
			return err
		}
		needsSync = true
		return nil
	})
	if err != nil || !needsSync {
		return err
	}
	if err = s.Sync(ctx, id); err != nil {
		return err
	}
	return s.repo.Payment.MarkFulfilled(ctx, txID)
}

// A lease serializes panel writes; generation checks preserve concurrent purchases.
// Network calls never hold a PostgreSQL transaction or account row lock.
func (s *BypassService) Sync(ctx context.Context, id uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var err error
	for i := 0; i < 5; i++ {
		err = s.syncOnce(ctx, id)
		if !errors.Is(err, repository.ErrBypassProjectionChanged) {
			return err
		}
	}
	return err
}
func (s *BypassService) syncOnce(ctx context.Context, id uuid.UUID) error {
	if s.panel == nil {
		return ErrBypassUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var projectionErr error
	err := s.repo.WithOperationLock(ctx, "bypass:"+id.String(), func(operationCtx context.Context) error {
		ctx := operationCtx
		r := s.repo
		version, err := r.Bypass.Generation(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		a, err := r.Bypass.Account(ctx, id, false)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		u, err := r.User.GetByID(ctx, id)
		if err != nil {
			return err
		}
		c, err := r.Bypass.Config(ctx)
		if err != nil {
			return err
		}
		expiry := time.Now().UTC()
		if u.ExpireAt.Valid {
			expiry = u.ExpireAt.Time
		}
		state := BypassPanelState{Username: a.VPNUsername, ShortUUID: a.ShortUUID, ExpireAt: expiry, Devices: max(1, u.DevicesCount), SquadIDs: c.SquadIDs}
		readCtx, readCancel := context.WithTimeout(ctx, 3*time.Second)
		remote, err := s.panel.User(readCtx, a.VPNUsername)
		readCancel()
		if errors.Is(err, sql.ErrNoRows) {
			if a.Provisioned {
				return fmt.Errorf("обходной аккаунт удалён из панели: автоматическое обнуление расхода запрещено")
			}
			if !c.Enabled || len(c.SquadIDs) == 0 {
				return ErrBypassUnavailable
			}
			state.LimitBytes = max(int64(1), a.PurchasedBytes)
			state.Active = u.IsActive && expiry.After(time.Now()) && a.PurchasedBytes > 0
			createCtx, createCancel := context.WithTimeout(ctx, 3*time.Second)
			remote, err = s.panel.Create(createCtx, state)
			createCancel()
		}
		if err != nil {
			return err
		}
		if remote.ShortUUID != a.ShortUUID {
			return fmt.Errorf("обходной аккаунт не соответствует сохранённому идентификатору")
		}
		// Lifetime accounting preserves purchased balance even if a panel operator resets
		// the period counter. A decreasing lifetime counter requires manual diagnosis.
		observed := max(remote.LifetimeBytes, remote.UsedBytes)
		if remote.LifetimeBytes < 0 || remote.UsedBytes < 0 || remote.LimitBytes < 0 {
			return fmt.Errorf("панель вернула неверный счётчик трафика")
		}
		if observed < a.ObservedBytes {
			state.Active = false
			state.LimitBytes = 1
			projectionErr = s.updateProjection(ctx, remote.ID, state)
			return fmt.Errorf("накопительный счётчик трафика уменьшился; обход отключён для проверки")
		}
		used := max(observed, a.UsedBytes)
		// LIMITED is authoritative even while the final node counters lag behind.
		// Account the missing tail once; preserve observed counters for rollback checks.
		if remote.Status == "LIMITED" && remote.LimitBytes > remote.UsedBytes {
			tail := remote.LimitBytes - remote.UsedBytes
			if observed > math.MaxInt64-tail {
				return fmt.Errorf("счётчик трафика переполнен")
			}
			used = max(used, observed+tail)
		}
		remaining, balanceErr := traffic.Remaining(a.PurchasedBytes, used)
		if balanceErr != nil {
			return balanceErr
		}
		// Carry the accounted tail into the period quota until node counters catch up.
		period := remote.UsedBytes + (used - observed)
		if period > math.MaxInt64-remaining {
			return fmt.Errorf("лимит трафика переполнен")
		}
		state.LimitBytes = max(int64(1), period+remaining)
		state.Active = c.Enabled && len(c.SquadIDs) > 0 && u.IsActive && expiry.After(time.Now()) && remaining > 0
		if !bypassProjectionMatches(remote, state) {
			projectionErr = s.updateProjection(ctx, remote.ID, state)
		}
		return r.WithTx(ctx, func(tx *repository.Repository) error {
			if err := tx.Bypass.SaveSyncVersion(ctx, id, used, observed, projectionErr == nil, version); err != nil {
				return err
			}
			if a.PurchasedBytes > 0 && remaining == 0 {
				return tx.Bypass.QueueExhaustion(ctx, id, a.PurchasedBytes)
			}
			return nil
		})
	})
	if err == nil {
		err = projectionErr
	}
	if err != nil {
		_ = s.repo.Bypass.MarkDirty(ctx, id)
	}
	return err
}

// Reserve time to commit observed usage after a slow panel PATCH times out.
func (s *BypassService) updateProjection(ctx context.Context, id int, state BypassPanelState) error {
	call, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return s.panel.Update(call, id, state)
}

// Reapplying ACTIVE on every poll can race with the panel's native limiter.
// Quotas are maintained in the panel; unchanged projections require no PATCH.
func bypassProjectionMatches(remote *BypassPanelUser, state BypassPanelState) bool {
	status := "DISABLED"
	if state.Active {
		status = "ACTIVE"
	}
	if remote.Status != status || remote.LimitBytes != state.LimitBytes || remote.TrafficLimitStrategy != "NO_RESET" ||
		!remote.ExpireAt.Truncate(time.Millisecond).Equal(state.ExpireAt.Truncate(time.Millisecond)) || remote.Devices != state.Devices || len(remote.SquadIDs) != len(state.SquadIDs) {
		return false
	}
	squads := make(map[uuid.UUID]bool, len(remote.SquadIDs))
	for _, id := range remote.SquadIDs {
		squads[id] = true
	}
	for _, id := range state.SquadIDs {
		if !squads[id] {
			return false
		}
	}
	return true
}

const bypassExhaustedMessage = "🌐 <b>Трафик для обхода закончился</b>\n\nСерверы «Обход» больше не подключаются. Пополните пакет, чтобы снова ими пользоваться.\n\nОбычные серверы продолжают работать, пока действует основная подписка. В VPN-приложении можно выбрать обычный сервер.\n\nДобавить трафик можно в приложении бота или командой /traffic."

// Delivery is independent of quota enforcement. Failures remain durable and retry;
// previously delivered or superseded quotas are never sent again in ordinary operation.
func (s *BypassService) DeliverExhaustionNotifications(ctx context.Context) error {
	if s.notif == nil {
		return nil
	}
	for i := 0; i < 20; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		found := false
		err := s.repo.WithTx(ctx, func(r *repository.Repository) error {
			id, quota, err := r.Bypass.ClaimExhaustion(ctx)
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			found = true
			preferences, err := r.NotificationPreferences(ctx, id)
			if err != nil {
				return err
			}
			if !preferences.Traffic {
				return r.Bypass.CancelExhaustion(ctx, id, quota)
			}
			account, err := r.Bypass.Account(ctx, id, false)
			if err != nil {
				return err
			}
			if account.PurchasedBytes != quota || account.UsedBytes < quota {
				return r.Bypass.CancelExhaustion(ctx, id, quota)
			}
			var markup *tele.ReplyMarkup
			if s.topupURL != "" {
				markup = &tele.ReplyMarkup{}
				markup.Inline(markup.Row(markup.WebApp("Добавить трафик", &tele.WebApp{URL: s.topupURL})))
			}
			sendErr := s.notif.SendWithMarkup(ctx, id, bypassExhaustedMessage, markup)
			if sendErr != nil {
				slog.Warn("Bypass exhaustion notification will retry", "user_id", id, "error", sendErr)
			}
			return r.Bypass.FinishExhaustion(ctx, id, quota, sendErr == nil)
		})
		if err != nil {
			return err
		}
		if !found {
			return nil
		}
	}
	return nil
}

func (s *BypassService) SaveOwnerConfig(ctx context.Context, c repository.BypassConfig, revision string) error {
	if err := s.ValidateConfig(ctx, c); err != nil {
		return err
	}
	return s.repo.SaveOwnerBypass(ctx, c, revision)
}

// Only local rule descriptions are safe to expose; upstream errors are opaque.
type BypassConfigValidationError struct{ error }
