package service

import (
	"context"
	"errors"
	"io"
	"time"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/google/uuid"
	tele "gopkg.in/telebot.v3"

	"remnawave-fusion/internal/applinks"
	"remnawave-fusion/internal/notifier"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/repository"
)

var (
	ErrTariffNotFound         = errors.New("тариф не найден")
	ErrInvalidDevices         = errors.New("invalid_devices_count")
	ErrUserNotFound           = errors.New("пользователь не найден")
	ErrActiveSubRequired      = errors.New("need_active_sub")
	ErrPaidTariffRequired     = errors.New("need_paid_tariff")
	ErrMinDeviceLimitReached  = errors.New("достигнут минимальный лимит устройств")
	ErrTrialAlreadyUsed       = errors.New("trial_used")
	ErrNoPreviousTariff       = errors.New("no_previous_tariff")
	ErrTicketNotFoundOrClosed = errors.New("обращение не найдено или уже закрыто")
	ErrInvalidLinkToken       = errors.New("неверный или устаревший токен привязки")
	ErrIdentityAlreadyLinked  = errors.New("этот способ входа уже привязан к вашему аккаунту")
)

type CheckoutResult struct {
	TransactionID string
	TariffName    string
	FinalPrice    float64
	PayURL        string
}

type DeviceCheckoutResult struct {
	TransactionID string
	Price         float64
	PayURL        string
}

type DeviceInfo struct {
	HWID string
	Name string
}

type PromoResultType string

const (
	PromoTypeDiscount PromoResultType = "discount"
	PromoTypeDays     PromoResultType = "days"
)

type PromoResult struct {
	Type     PromoResultType
	Value    int
	GrantRef string
}

type TrialResult struct {
	Days       int
	ExpireTime time.Time
}

type UserDTO struct {
	ID                   string                   `json:"id"`
	Email                string                   `json:"email"`
	TgUsername           string                   `json:"tg_username"`
	SubscriptionURL      string                   `json:"subscription_url"`
	AppLinks             map[string]applinks.Link `json:"app_links,omitempty"`
	ExpireAt             string                   `json:"expire_at"` // ДОБАВЛЕНО
	IsActive             bool                     `json:"is_active"`
	DevicesCount         int                      `json:"devices_count"`
	AgreementsAccepted   bool                     `json:"agreements_accepted"`
	OnboardingCompleted  bool                     `json:"onboarding_completed"`
	HasTelegram          bool                     `json:"has_telegram"`
	TariffID             string                   `json:"tariff_id"`
	ActiveDiscount       int                      `json:"active_discount"`
	DiscountTariffIDs    []string                 `json:"discount_tariff_ids"`
	ActivePromoCode      string                   `json:"active_promo_code"`
	DiscountReserved     bool                     `json:"discount_reserved"`
	ScheduledDeviceLimit int                      `json:"scheduled_device_limit"`
}

type ProfileView struct {
	TrialPending bool    `json:"trial_pending"`
	TrialStatus  string  `json:"trial_status"`
	User         UserDTO `json:"user"`
	DaysLeft     int     `json:"days_left"`
	DiscountText string  `json:"discount_text"`
	StatusText   string  `json:"status_text"`
	DevicesText  string  `json:"devices_text"`
	HasActiveVPN bool    `json:"has_active_vpn"`
	HasBought    bool    `json:"has_bought"`
}

type ReplyRequest struct {
	Media       *IncomingMedia
	RequestID   string
	TicketID    string
	Text        string
	AdminID     int
	AdminName   string
	FileBytes   []byte
	FileName    string
	ContentType string
}

type IncomingMedia struct {
	RequestID string
	Identity  string
	Type      string
	FileName  string
	MimeType  string
	Size      int64
	Reader    io.Reader
	// Open is lazy: the service admits the actor and reserves resources first.
	Open func(context.Context) (io.ReadCloser, error)
}

type UserSupportMessageReq struct {
	SenderID   uuid.UUID
	SenderName string
	Text       string
	Caption    string
	Media      *IncomingMedia
	RawMsg     *tele.Message
}

type IAuthService interface {
	SendOTP(ctx context.Context, email string) error
	VerifyOTP(ctx context.Context, email, code string) (bool, error)
	ValidateTelegramWebAppData(initData, botToken string) (*TelegramUser, error)
}

type IAccountLinkService interface {
	GenerateTelegramLinkToken(ctx context.Context, userID uuid.UUID) (string, error)
	ProcessTelegramLink(ctx context.Context, token string, tgID int64, tgName string) (string, error)
	ProcessEmailLink(ctx context.Context, userID uuid.UUID, email string) (string, error)
}

type IBillingService interface {
	CreateSubscriptionInvoice(ctx context.Context, payManager *payment.Manager, userID uuid.UUID, tgUsername, botUsername string, tariffID uuid.UUID) (*CheckoutResult, error)
	// CreateSubscriptionInvoiceForDevices — то же, но с явно выбранным числом устройств (слайдер в Mini App).
	// devices <= 0 означает «как раньше»: продление с текущим лимитом пользователя.
	CreateSubscriptionInvoiceForDevices(ctx context.Context, payManager *payment.Manager, userID uuid.UUID, tgUsername, botUsername string, tariffID uuid.UUID, devices int) (*CheckoutResult, error)
	CreateDeviceInvoice(ctx context.Context, payManager *payment.Manager, userID uuid.UUID, tgUsername, botUsername string) (*DeviceCheckoutResult, error)
	ExecuteSubscriptionPurchase(ctx context.Context, txID string, userID uuid.UUID, tariffID uuid.UUID, devicesCount int) error
	ExecuteDevicePurchase(ctx context.Context, txID string, userID uuid.UUID) error
}

type IPricingService interface {
	CalculateRenewalPrice(ctx context.Context, userID uuid.UUID, tariff *repository.Tariff) (float64, int, error)
	CalculatePriceForDevices(ctx context.Context, userID uuid.UUID, tariff *repository.Tariff, devices int) (float64, int, error)
	CalculateDeviceAddPrice(ctx context.Context, userID uuid.UUID) (float64, error)
}

type IVPNService interface {
	SyncDeviceCount(ctx context.Context, userID uuid.UUID) error
	SyncSubscription(ctx context.Context, userID uuid.UUID) error
	Client() *remapi.ClientExt
}

type IUserService interface {
	GetProfileView(ctx context.Context, userID uuid.UUID) (*ProfileView, error)
	GetSettings(ctx context.Context) repository.AppSettings
	ActivatePromo(ctx context.Context, userID uuid.UUID, rawCode string) (*PromoResult, string, error)
}

type IBenefitService interface {
	GrantInitialBenefit(ctx context.Context, userID uuid.UUID) error
	GrantBenefit(ctx context.Context, userID uuid.UUID, bType, reason string, days int) error
}

type IAutomationService interface {
	ProcessAutomations(ctx context.Context) error
}

type IDeviceService interface {
	GetUserDevices(ctx context.Context, userID uuid.UUID) ([]DeviceInfo, int, error)
	UnbindHWID(ctx context.Context, userID uuid.UUID, hwid string) error
	ScheduleDeviceLimitDecrease(ctx context.Context, userID uuid.UUID, targetLimit int) error
}

type ISupportService interface {
	SetSupportBot(b *tele.Bot)
	SetNotifier(n notifier.Notifier)
	DeliverSupportNotifications(ctx context.Context) error
	ReplyToTicket(ctx context.Context, req ReplyRequest) error
	CloseTicket(ctx context.Context, ticketID string) error
	HandleCloseCmdFromGroup(ctx context.Context, threadID int) (string, error)
	HandleAdminTopicMessage(ctx context.Context, threadID int, adminID int64, adminName, text, caption string, media ...*IncomingMedia) error
	ProcessUserMessage(ctx context.Context, req UserSupportMessageReq) error
	ProcessWebUserMessage(ctx context.Context, userID uuid.UUID, text string, fileBytes []byte, fileName, contentType string, requestID ...string) error
	CleanupMedia(ctx context.Context) error
}

type IAdminService interface {
	CreateOwnerTeamMember(ctx context.Context, login, password, role, name string, telegramID int64) error
	CreateTeamMember(ctx context.Context, login, password, role, name string, telegramID int64) error
}

type IStatsService interface {
	GetAdminStats(ctx context.Context) (*repository.AdminStats, error)
}

type IFraudService interface {
	LogSuspiciousActivity(ctx context.Context, userID uuid.UUID, signalType, description string, riskWeight int) error
}
