package service

import (
	"net/url"
	"strings"
	"time"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"

	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/notifier"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/storage"
)

type Services struct {
	Onboarding    *OnboardingService
	GuideImages   *GuideImagesService
	Auth          IAuthService
	AccountLink   IAccountLinkService
	Billing       IBillingService
	Pricing       IPricingService
	VPN           IVPNService
	User          IUserService
	Device        IDeviceService
	Support       ISupportService
	Admin         IAdminService
	Stats         IStatsService
	Benefit       IBenefitService
	Automation    IAutomationService
	Fraud         IFraudService
	Bypass        IBypassService
	Subscription  *UnifiedSubscriptionService
	Notifications *CustomerNotificationService
}

func New(
	cfg *config.Config,
	repo *repository.Repository,
	remClient *remapi.ClientExt,
	storageManager *storage.Manager,
	stateManager *state.Manager,
	notif notifier.Notifier,
) *Services {
	fraudSvc := NewFraudService(repo)
	authSvc := NewAuthService(repo, stateManager, notif, fraudSvc)
	if cfg != nil {
		authSvc.telegramExchangeTTL = time.Duration(cfg.TelegramExchangeTTLSeconds) * time.Second
	}
	vpnSvc := NewVPNService(cfg, repo, remClient)
	var panel BypassPanel
	if remClient != nil {
		panel = &RemnawaveBypassPanel{Client: remClient}
	}
	bypassSvc := NewBypassService(repo, panel, notif)
	if cfg != nil {
		bypassSvc.returnURL = checkoutReturnURL("", cfg.UserDomain)
		if link, err := url.Parse(cfg.MiniAppURL); err == nil && link.Scheme == "https" && link.Host != "" {
			link.Path = strings.TrimRight(link.Path, "/") + "/billing"
			q := link.Query()
			q.Set("target", "bypass")
			link.RawQuery = q.Encode()
			bypassSvc.topupURL = link.String()
		}
	}
	vpnSvc.bypass = bypassSvc
	unifiedSvc := NewUnifiedSubscriptionService(repo, cfg)
	accountLinkSvc := NewAccountLinkService(repo, stateManager, vpnSvc, fraudSvc)
	pricingSvc := NewPricingService(repo)
	billingSvc := NewBillingService(repo, vpnSvc, pricingSvc)
	userSvc := NewUserService(cfg, repo, vpnSvc)
	userSvc.unified = unifiedSvc
	deviceSvc := NewDeviceService(repo, pricingSvc, remClient)
	supportSvc := NewSupportService(cfg, repo, storageManager)
	adminSvc := NewAdminService(repo)
	statsSvc := NewStatsService(repo, stateManager)
	benefitSvc := NewBenefitService(cfg, repo, vpnSvc, bypassSvc)
	automationSvc := NewAutomationService(repo, benefitSvc, notif)
	notifications := NewCustomerNotificationService(repo, cfg, notif)

	return &Services{
		Onboarding:    NewOnboardingService(repo, cfg),
		GuideImages:   NewGuideImagesService(repo, storageManager),
		Auth:          authSvc,
		AccountLink:   accountLinkSvc,
		Billing:       billingSvc,
		Pricing:       pricingSvc,
		VPN:           vpnSvc,
		User:          userSvc,
		Device:        deviceSvc,
		Support:       supportSvc,
		Admin:         adminSvc,
		Stats:         statsSvc,
		Benefit:       benefitSvc,
		Automation:    automationSvc,
		Fraud:         fraudSvc,
		Bypass:        bypassSvc,
		Subscription:  unifiedSvc,
		Notifications: notifications,
	}
}
