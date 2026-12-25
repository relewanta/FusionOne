package r1profile

import (
	"context"
	"database/sql"
	"net/http"
	"strconv"
	"strings"
	"time"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/http/guideimage"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/logger"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/notifier"
	"remnawave-fusion/internal/recovery"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/storage"
	"remnawave-fusion/internal/worker"
)

// All ports are server-owned. No outbound Telegram/PSP/native call is made here.
// OTP is absent until an explicitly configured delivery adapter is supplied.
type CanonicalAuthConfig struct {
	Logs            *logger.ManagedLogs
	SnapshotRestore bool
	ClosedTest      *ClosedTestPolicy
	Config          *config.Config
	State           *state.Manager
	VerifiedSkew    *time.Duration
	Now             func() time.Time
	OTP             web.RestoreOTPPort
	Journal         *recovery.SecurityJournal
	Guard           *recovery.Guard
	AttemptEvidence v1candidate.AttemptEvidenceResolver
	RefundEvidence  RefundEvidenceResolver
	NativeQueue     *v1candidate.VPNQueue
}
type CanonicalIngress struct {
	c                     CanonicalAuthConfig
	users                 *v1candidate.Identities
	reader                *v1candidate.RestoreSessionReader
	sessionSource         service.RestoreLinkSource
	initialSetup          bool
	security              *repository.Repository
	allocator             *v1candidate.PeriodAllocator
	quota                 *v1candidate.QuotaStore
	credentials           *v1candidate.CredentialRevoke
	logout                *service.SessionRevocations
	admin                 *admin.Handler
	publicWeb             *web.Handler
	guideImages           *service.GuideImagesService
	publisher             *v1candidate.CatalogPublisher
	business              *web.Handler
	devices               *v1candidate.DeviceAdmissionStore
	deviceAuthority       *canonicalDeviceOwner
	quoteConfigured       bool
	quoteDefaults         quoteSettings
	promos                *service.UserService
	support               *service.SupportService
	orders                *v1candidate.OrderReads
	legal                 *v1candidate.LegalArchive
	legalPublisher        *v1candidate.LegalArchive
	consentSlots          chan struct{}
	finance               func(context.Context) error
	paymentCheck          func(context.Context, string, string) error
	receipts              http.Handler
	nativeFeed            bool
	feed                  *web.Handler
	subscription          *service.UnifiedSubscriptionService
	benefits              *v1candidate.BenefitRuntime
	mailingQueue          *asynq.Client
	mailingSender         *notifier.CompositeNotifier
	customerNotifier      *notifier.CompositeNotifier
	mailingWorker         *worker.WorkerServer
	customerNotifications *service.CustomerNotificationService
}

func NewCanonicalIngress(ctx context.Context, db *sql.DB, a *v1candidate.PeriodAllocator, c CanonicalAuthConfig) (*CanonicalIngress, error) {
	if c.SnapshotRestore && (c.Journal != nil || c.Guard != nil) {
		return nil, ErrStartup
	}
	if c.Config == nil || c.State == nil || c.State.Client() == nil || c.Now == nil || c.Config.MFAKeys == nil || a == nil || len(c.Config.JWTAdminSecret) < 32 || len(c.Config.JWTUserSecret) < 32 || c.Config.JWTAdminSecret == c.Config.JWTUserSecret || !c.Config.MFAKeys.IndependentFrom(c.Config.JWTAdminSecret, c.Config.JWTUserSecret, c.Config.BotToken, c.Config.SMTPPass) {
		return nil, ErrStartup
	}
	// Metrics are a separate private authority, never a reused login/MFA secret.
	if token := c.Config.MetricsToken; len(token) >= 32 {
		if !c.Config.MFAKeys.IndependentFrom(token) {
			return nil, ErrStartup
		}
		for _, secret := range []string{c.Config.JWTAdminSecret, c.Config.JWTUserSecret, c.Config.BotToken, c.Config.SMTPPass} {
			if secret != "" && secret == token {
				return nil, ErrStartup
			}
		}
	}
	if c.Config.BotToken != "" && (c.Config.TelegramExchangeTTLSeconds <= 0 || c.Config.TelegramExchangeTTLSeconds >= 23*3600 || c.Config.TelegramSessionTTLSeconds < c.Config.TelegramExchangeTTLSeconds || c.Config.TelegramSessionTTLSeconds > 7*86400) {
		return nil, ErrStartup
	}
	users, err := v1candidate.NewIdentities(ctx, db)
	if err != nil {
		return nil, ErrStartup
	}
	reader, err := v1candidate.NewRestoreSessionReader(db, c.VerifiedSkew)
	if err != nil {
		return nil, ErrStartup
	}
	if c.OTP == nil && c.Config.SMTPHost != "" {
		delivery := notifier.NewSMTPNotifier(c.Config)
		otp, e := service.NewRestoreOTP(service.NewAuthService(nil, c.State, delivery, nil), reader, c.Now)
		if e != nil {
			return nil, ErrStartup
		}
		c.OTP = otp
	}
	repo := repository.New(db) // Only canonical-compatible security/admin methods below.
	if c.Guard != nil {
		if c.Journal != nil {
			return nil, ErrStartup
		}
		c.Journal, err = recovery.NewSecurityJournal(c.Guard, func(ctx context.Context, i recovery.SecurityIntent) error {
			p := actor.FromContext(ctx)
			if i.Kind != "logout" || i.Actor != string(p.Kind)+":"+p.ID {
				return actor.ErrForbidden
			}
			if i.SubjectKind == "user" {
				if p.Authorize(actor.Self, i.SubjectID) != nil {
					return actor.ErrForbidden
				}
				id, e := uuid.Parse(i.SubjectID)
				if e != nil {
					return actor.ErrForbidden
				}
				_, e = users.ByID(ctx, id)
				return e
			}
			if i.SubjectKind == "admin" && p.Authorize(actor.Support, "") == nil {
				id, e := strconv.Atoi(p.ID)
				if e != nil {
					return actor.ErrForbidden
				}
				a, e := repo.AdminUser.GetByID(ctx, id)
				if e != nil || a.Role != p.Role || repository.AdminSecuritySubject(a) != i.SubjectID {
					return actor.ErrForbidden
				}
				return nil
			}
			return actor.ErrForbidden
		}, c.Now)
		if err != nil {
			return nil, ErrStartup
		}
	}
	logout, err := service.NewSessionRevocations(repo, reader, c.Journal, reader.EmergencySecurity, c.Config.JWTAdminSecret, c.Config.JWTUserSecret, c.Now)
	if err != nil {
		return nil, ErrStartup
	}
	if c.SnapshotRestore {
		logout, err = logout.WithSnapshotRestore()
		if err != nil {
			return nil, ErrStartup
		}
	}
	logout, err = logout.WithUserLookup(func(ctx context.Context, id uuid.UUID) error { _, err := users.ByID(ctx, id); return err })
	if err != nil {
		return nil, ErrStartup
	}
	imageStorage, err := storage.NewManager(c.Config)
	if err != nil {
		return nil, ErrStartup
	}
	guideImages := service.NewGuideImagesService(repo, imageStorage)
	services := &service.Services{GuideImages: guideImages, Admin: service.NewAdminService(repo)}
	if c.Config.PanelURL != "" && c.Config.APIToken != "" {
		panel, panelErr := remapi.NewClient(c.Config.PanelURL, remapi.StaticToken{Token: c.Config.APIToken}, remapi.WithClient(&http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}))
		if panelErr != nil {
			return nil, ErrStartup
		}
		services.VPN = service.NewVPNService(c.Config, repo, remapi.NewClientExt(panel))
	}
	var mailingQueue *asynq.Client
	var mailingSender *notifier.CompositeNotifier
	if strings.TrimSpace(c.Config.RedisURL) != "" {
		mailingQueue = asynq.NewClient(asynq.RedisClientOpt{Addr: c.Config.RedisURL})
		mailingSender = notifier.NewCompositeNotifier(nil, repo, notifier.NewSMTPNotifier(c.Config), c.Config)
	}
	adm, err := admin.NewHandler(c.Config, repo, services, mailingQueue, c.State, mailingSender).WithR1RestoreSessions(reader, c.Now)
	if err != nil {
		if mailingQueue != nil {
			_ = mailingQueue.Close()
		}
		return nil, ErrStartup
	}
	adm, err = adm.WithR1SessionRevocations(logout)
	if err != nil {
		if mailingQueue != nil {
			_ = mailingQueue.Close()
		}
		return nil, ErrStartup
	}
	adm.SetManagedLogs(c.Logs)
	legal, err := v1candidate.NewLegalArchive(ctx, db, c.Now, canonicalLegalAuthority{})
	if err != nil {
		if mailingQueue != nil {
			_ = mailingQueue.Close()
		}
		return nil, ErrStartup
	}
	legalPublisher, err := v1candidate.NewLegalArchive(ctx, db, func() time.Time { return c.Now().UTC().Truncate(time.Microsecond) }, canonicalOwnerConfirmedLegalAuthority{})
	if err != nil {
		if mailingQueue != nil {
			_ = mailingQueue.Close()
		}
		return nil, ErrStartup
	}
	benefits, err := v1candidate.NewBenefitRuntime(a, canonicalLegalAuthority{}, "canonical-benefit-runtime", time.Minute)
	if err != nil {
		if mailingQueue != nil {
			_ = mailingQueue.Close()
		}
		return nil, ErrStartup
	}
	publicWeb := web.NewHandler(c.Config, repo, nil, nil, nil, c.State, nil, nil, nil)
	ingress := &CanonicalIngress{c: c, users: users, reader: reader, sessionSource: reader, security: repo, allocator: a, logout: logout, admin: adm, publicWeb: publicWeb, guideImages: guideImages, legal: legal, legalPublisher: legalPublisher, benefits: benefits, mailingQueue: mailingQueue, mailingSender: mailingSender, consentSlots: make(chan struct{}, 2)}
	customerNotifier := mailingSender
	if customerNotifier == nil && c.Config.SMTPHost != "" {
		customerNotifier = notifier.NewCompositeNotifier(nil, repo, notifier.NewSMTPNotifier(c.Config), c.Config)
	}
	if customerNotifier != nil {
		// Customer notifications are part of the R1 runtime. The legacy user
		// repository reads columns that do not exist in the canonical schema,
		// so scope a canonical GetByID adapter to this existing notification
		// path (including the notifier's recipient lookup).
		notificationRepo := *repo
		notificationRepo.User = canonicalNotificationUsers{UserRepository: repo.User, db: db}
		customerNotifier = notifier.NewCompositeNotifier(nil, &notificationRepo, notifier.NewSMTPNotifier(c.Config), c.Config)
		ingress.customerNotifier = customerNotifier
		ingress.customerNotifications = service.NewCustomerNotificationService(&notificationRepo, c.Config, customerNotifier)
	}
	if mailingQueue != nil && mailingSender != nil {
		ingress.mailingWorker = worker.NewMailingWorkerServer(c.Config, repo, mailingSender, mailingQueue)
	}
	if ingress.bindSupport(ctx) != nil {
		if mailingQueue != nil {
			_ = mailingQueue.Close()
		}
		return nil, ErrStartup
	}
	if ingress.bindStaffSecurity() != nil {
		if mailingQueue != nil {
			_ = mailingQueue.Close()
		}
		return nil, ErrStartup
	}
	// Even with sales closed, keep owner-only R1 operations on canonical
	// sources. This prevents admin reads from falling through to legacy tables.
	if ingress.bindOwnerSources() != nil || ingress.bindBusiness(ctx, nil) != nil {
		if mailingQueue != nil {
			_ = mailingQueue.Close()
		}
		return nil, ErrStartup
	}
	return ingress, nil
}

func (s *CanonicalIngress) closeMailingQueue() error {
	if s == nil || s.mailingQueue == nil {
		return nil
	}
	return s.mailingQueue.Close()
}

func (s *CanonicalIngress) Handler() http.Handler {
	routes := http.NewServeMux()
	routes.HandleFunc("GET /api/sub/{token}", func(w http.ResponseWriter, r *http.Request) {
		if s.feed == nil {
			httputil.RespondError(w, 503, "subscription_feed_unavailable")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		s.feed.HandleCombinedSubscription(w, r.WithContext(ctx))
	})
	routes.HandleFunc("GET /api/public/pricing", s.pricing)
	routes.HandleFunc("GET /api/web/config", s.publicConfig)
	if s.publicWeb != nil {
		// Public VPN-client redirects are used by the account setup flow. Keep
		// the existing validated redirect implementation on the canonical
		// ingress instead of letting these paths fall through to the 503 fence.
		routes.HandleFunc("GET /api/redirect", s.publicWeb.HandleAppRedirect)
		routes.HandleFunc("GET /api/redirect-script.js", s.publicWeb.HandleAppRedirectScript)
		routes.HandleFunc("GET /api/web/pwa/manifest", s.publicWeb.HandlePWAManifest)
		routes.HandleFunc("GET /api/web/pwa/icon", s.publicWeb.HandlePWAIcon)
		routes.HandleFunc("GET /logo.png", s.publicWeb.HandleLogo)
		routes.HandleFunc("GET /api/web/guides", s.publicWeb.HandleGuideArticles)
		routes.HandleFunc("GET /api/web/guides/{slug}", s.publicWeb.HandleGuideArticles)
	}
	routes.HandleFunc("GET /api/public/legal/{version}/{kind}", s.legalDocument)
	routes.HandleFunc("POST /api/user/agreements/accept", s.acceptAgreements)
	routes.HandleFunc("POST /api/auth/telegram/miniapp", s.miniapp)
	routes.HandleFunc("POST /api/auth/send-code", s.sendCode)
	routes.HandleFunc("POST /api/auth/verify", s.verifyCode)
	routes.HandleFunc("POST /api/auth/logout", s.logoutUser)
	routes.HandleFunc("GET /api/user/me", s.profile)
	routes.HandleFunc("POST /api/user/email/send-code", s.businessUser(s.sendAccountEmailCode))
	routes.HandleFunc("POST /api/user/email/verify", s.businessUser(s.verifyAccountEmailCode))
	routes.HandleFunc("GET /api/user/link/telegram", s.businessUser(s.business.HandleGenerateTelegramLink))
	routes.HandleFunc("GET /api/user/notifications", s.userNotifications)
	routes.HandleFunc("PUT /api/user/notifications", s.userNotifications)
	routes.HandleFunc("POST /api/user/notifications/timezone", s.userNotifications)
	routes.HandleFunc("POST /api/user/notifications/open", s.recordNotificationOpen)
	routes.HandleFunc("POST /api/user/onboarding/complete", s.completeOnboarding)
	routes.HandleFunc("GET /api/files/{id}", s.supportFile)
	routes.HandleFunc("GET /api/user/support/messages", s.supportUser(s.supportMessages))
	routes.HandleFunc("GET /api/user/support/state", s.supportUser(s.supportState))
	routes.HandleFunc("POST /api/user/support/read", s.supportUser(s.supportRead))
	routes.HandleFunc("POST /api/user/support/messages", s.supportUser(s.sendSupport))
	routes.HandleFunc("GET /api/admin/support/messages", s.supportStaff(s.supportMessages))
	routes.HandleFunc("POST /api/admin/support/messages", s.supportStaff(s.sendSupport))
	routes.HandleFunc("POST /api/admin/support/reply", s.supportStaff(s.sendSupport))
	routes.HandleFunc("GET /api/admin/support/tickets", s.supportStaff(s.supportQueue))
	routes.HandleFunc("POST /api/admin/support/read", s.supportStaff(s.supportTicketRead))
	routes.HandleFunc("POST /api/admin/support/close", s.supportStaff(s.supportTicketClose))
	routes.HandleFunc("POST /api/admin/support/claim", s.supportStaff(s.supportTicketClaim))
	routes.HandleFunc("GET /api/admin/support/notes", s.staffRequest(s.supportInternalNotes, false))
	routes.HandleFunc("POST /api/admin/support/notes", s.staffRequest(s.supportInternalNotes, false))
	routes.HandleFunc("GET /api/admin/support/templates", s.supportStaff(s.supportTemplates))
	routes.HandleFunc("POST /api/admin/support/templates", s.supportStaff(s.supportTemplates))
	routes.HandleFunc("DELETE /api/admin/support/templates", s.supportStaff(s.supportTemplates))
	routes.HandleFunc("GET /api/user/devices", s.businessUser(s.business.HandleR1DeviceRegistry))
	routes.HandleFunc("POST /api/user/devices/{id}/unbind", s.businessUser(s.business.HandleR1DeviceUnbind))
	routes.HandleFunc("GET /api/user/devices/cancel", s.businessUser(s.business.HandleDeviceDecreaseView))
	routes.HandleFunc("POST /api/user/devices/cancel", s.businessUser(s.business.HandleCancelDeviceSlot))
	routes.HandleFunc("GET /api/admin/payment-cases", s.businessStaff(s.paymentCases))
	routes.HandleFunc("POST /api/admin/catalog/publication", s.businessStaff(s.publishCatalog))
	routes.HandleFunc("POST /api/admin/legal/publication", s.businessStaff(s.publishOwnerConfirmedLegal))
	routes.HandleFunc("GET /api/admin/legal/draft", s.businessStaff(s.adminLegalDraft))
	routes.HandleFunc("PUT /api/admin/legal/draft", s.businessStaff(s.adminLegalDraft))
	routes.HandleFunc("GET /api/admin/legal/revisions", s.businessStaff(s.adminLegalHistory))
	routes.HandleFunc("GET /api/admin/legal/revisions/{version}", s.businessStaff(s.adminLegalRevision))
	routes.HandleFunc("POST /api/admin/legal/paid-consent", s.businessStaff(s.initializePaidConsent))
	routes.HandleFunc("GET /api/admin/trial-switch", s.businessStaff(s.trialSwitch))
	routes.HandleFunc("POST /api/admin/trial-switch", s.businessStaff(s.trialSwitch))
	routes.HandleFunc("POST /api/admin/add_days", s.businessStaff(s.ownerSourceDays))
	routes.HandleFunc("POST /api/admin/set_devices", s.businessStaff(s.admin.HandleWebAdminSetDevices))
	routes.HandleFunc("GET /api/user/conditions", s.businessUser(s.business.HandleR1Conditions))
	routes.HandleFunc("GET /api/user/orders", s.businessUser(s.business.HandleR1Orders))
	routes.HandleFunc("GET /api/user/orders/current-subscription", s.businessUser(s.business.HandleR1CurrentSubscriptionOrder))
	routes.HandleFunc("GET /api/user/orders/{id}", s.businessUser(s.business.HandleR1Order))
	routes.HandleFunc("POST /api/user/orders/{id}/check-payment", s.businessUser(s.business.HandleR1OrderCheckPayment))
	routes.HandleFunc("GET /api/user/payments", s.businessUser(s.paymentHistory))
	routes.HandleFunc("GET /api/user/payments/{id}", s.businessUser(s.paymentStatus))
	routes.HandleFunc("POST /api/user/subscription/rotate", s.businessUser(s.rotateSubscription))
	routes.HandleFunc("GET /api/user/order-options", s.businessUser(s.business.HandleR1PurchaseOptions))
	routes.HandleFunc("POST /api/user/orders/preview", s.businessUser(s.business.HandleR1Preview))
	routes.HandleFunc("GET /api/user/bypass", s.businessUser(s.business.HandleR1Bypass))
	routes.HandleFunc("POST /api/user/promo", s.businessUser(s.redeemPromo))
	routes.HandleFunc("POST /api/user/orders/quote", s.businessUser(s.quoteOrder))
	routes.HandleFunc("POST /api/user/orders/{id}/pay", s.businessUser(s.business.HandleR1OrderPay))
	routes.HandleFunc("POST /api/admin/login", s.admin.HandleWebAdminLogin)
	routes.HandleFunc("POST /api/admin/logout", s.admin.HandleWebAdminLogout)
	// MFA recovery uses a short-lived one-use capability plus Owner credentials;
	// it must be reachable without an existing admin cookie, while remaining
	// behind the global restore-policy, origin, and request-safety middleware.
	routes.HandleFunc("POST /api/admin/mfa/recovery/start", s.admin.HandleOwnerMFARecoveryStart)
	routes.HandleFunc("POST /api/admin/mfa/recovery/complete", s.admin.HandleOwnerMFARecoveryComplete)
	routes.HandleFunc("GET /api/admin/me", s.adminMe)
	// Sales administration is bound independently of the commercial profile.
	// Activating sales still requires the configured resume authority.
	routes.HandleFunc("GET /api/admin/operations", s.businessStaff(s.admin.HandleOperations))
	routes.HandleFunc("POST /api/admin/operations", s.businessStaff(s.admin.HandleOperations))
	routes.HandleFunc("GET /api/admin/logs", s.staffRequest(s.admin.HandleFullLogs, true))
	routes.HandleFunc("POST /api/admin/logs/erase", s.staffRequest(s.admin.HandleEraseLogs, true))
	routes.HandleFunc("GET /api/admin/stats", s.staffRequest(s.adminStats, true))
	routes.HandleFunc("GET /api/admin/users", s.staffRequest(s.adminUsers, false))
	routes.HandleFunc("GET /api/admin/user_history", s.staffRequest(s.adminUserHistory, false))
	routes.HandleFunc("GET /api/admin/audit", s.staffRequest(s.adminAudit, true))
	routes.HandleFunc("GET /api/admin/automations", s.staffRequest(s.automations, true))
	routes.HandleFunc("POST /api/admin/automations", s.staffRequest(s.automations, true))
	routes.HandleFunc("PUT /api/admin/automations/{id}", s.staffRequest(s.automations, true))
	routes.HandleFunc("DELETE /api/admin/automations/{id}", s.staffRequest(s.automations, true))
	routes.HandleFunc("GET /api/admin/promocodes", s.staffRequest(s.adminPromos, true))
	routes.HandleFunc("POST /api/admin/promocodes", s.staffRequest(s.adminPromos, true))
	routes.HandleFunc("PUT /api/admin/promocodes", s.staffRequest(s.adminPromos, true))
	routes.HandleFunc("DELETE /api/admin/promocodes", s.staffRequest(s.adminPromos, true))
	routes.HandleFunc("GET /api/admin/tariffs", s.staffRequest(s.adminTariffsRead, true))
	routes.HandleFunc("POST /api/admin/tariffs", s.staffRequest(s.adminTariffsRead, true))
	routes.HandleFunc("PUT /api/admin/tariffs/{id}", s.staffRequest(s.adminTariffsRead, true))
	routes.HandleFunc("DELETE /api/admin/tariffs/{id}", s.staffRequest(s.adminTariffsRead, true))
	routes.HandleFunc("GET /api/admin/bypass", s.staffRequest(s.adminBypass, true))
	routes.HandleFunc("POST /api/admin/bypass", s.staffRequest(s.adminBypass, true))
	routes.HandleFunc("PUT /api/admin/bypass/packages/{id}", s.staffRequest(s.adminBypassPackage, true))
	routes.HandleFunc("GET /api/admin/squads", s.staffRequest(s.admin.HandleWebAdminSquads, true))
	routes.HandleFunc("GET /api/admin/settings", s.staffRequest(s.admin.HandleWebAdminSettingsGet, true))
	routes.HandleFunc("GET /api/admin/settings/quotes", s.businessStaff(s.adminQuoteSettings))
	routes.HandleFunc("PUT /api/admin/settings/quotes", s.businessStaff(s.adminQuoteSettings))
	routes.HandleFunc("POST /api/admin/settings_save", s.staffRequest(s.saveAdminSettings, true))
	routes.HandleFunc("POST /api/admin/logo", s.staffRequest(s.admin.HandleWebAdminSetLogo, true))
	// Notification scenario/history and mailing delivery are existing services
	// with explicit opt-in checks in the recipient worker. Reuse those owner
	// handlers behind the canonical Owner/session fence.
	routes.HandleFunc("GET /api/admin/notifications", s.staffRequest(s.admin.HandleNotifications, true))
	routes.HandleFunc("PUT /api/admin/notifications/scenarios", s.staffRequest(s.admin.HandleNotificationScenarios, true))
	routes.HandleFunc("GET /api/admin/mailings", s.staffRequest(s.admin.HandleAdminMailings, true))
	routes.HandleFunc("POST /api/admin/mailing", s.staffRequest(s.adminMailing, true))
	// The canonical admin_users table retains the existing public team DTO and
	// revision logic. Keep this read on the authenticated canonical staff fence.
	routes.HandleFunc("GET /api/admin/team", s.staffRequest(s.admin.HandleWebAdminTeam, false))
	routes.HandleFunc("POST /api/admin/team", s.staffRequest(s.admin.HandleWebAdminTeam, true))
	routes.HandleFunc("DELETE /api/admin/team", s.staffRequest(s.admin.HandleWebAdminTeam, true))
	routes.HandleFunc("GET /api/admin/security", s.staffSecurity(s.admin.HandleSecurity))
	routes.HandleFunc("POST /api/admin/security", s.staffSecurity(s.admin.HandleSecurity))
	routes.HandleFunc("POST /api/admin/guide-images", s.businessStaff(s.admin.HandleGuideImageUpload))
	routes.HandleFunc("GET /api/admin/guide-images", s.businessStaff(s.admin.HandleGuideImagesList))
	routes.HandleFunc("DELETE /api/admin/guide-images/{id}", s.businessStaff(s.admin.HandleGuideImageDelete))
	routes.HandleFunc("GET /api/admin/guide-images/{id}", s.businessStaff(s.admin.HandleGuideImagePreview))
	routes.HandleFunc("GET /api/web/guide-images/{id}", func(w http.ResponseWriter, r *http.Request) {
		guideimage.Serve(w, r, s.security, s.guideImages, false)
	})
	routes.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/admin/") {
			if _, ok := s.staff(w, r, true); !ok {
				return
			}
		}
		unavailable(w)
	})
	gate, err := middleware.RestoreSessionGate(s.sessionSource, s.c.Config.JWTAdminSecret, s.c.Config.JWTUserSecret, s.c.Now)
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { unavailable(w) })
	}
	protected := middleware.AdminRequestSafety(s.c.Config)(middleware.SupportRequestSafety(s.c.Config)(middleware.LocalAdminSessionOnly(s.c.Config.JWTAdminSecret)(gate(routes))))
	if !s.initialSetup {
		protected = s.initialAdminFallback(protected)
	}
	return httputil.TrustedProxyHeaders(s.c.Config.TrustedProxyCIDRs)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Merchant authentication/commit-before-ACK is independent of user JWTs and
		// restore holds. This path retains receipts only; no callback grants rights.
		if r.URL.Path == "/payment/webhook" || strings.HasPrefix(r.URL.Path, "/payment/webhook/") {
			if s.receipts == nil {
				httputil.RespondError(w, 503, "payment_callbacks_unavailable")
				return
			}
			s.receipts.ServeHTTP(w, r)
			return
		}
		protected.ServeHTTP(w, r)
	}))
}
func unavailable(w http.ResponseWriter) {
	httputil.RespondError(w, 503, "canonical_consumer_unavailable")
}
func unauthorized(w http.ResponseWriter) { httputil.RespondError(w, 401, "session_unavailable") }
func (s *CanonicalIngress) policy(ctx context.Context) (auth.RestoreSessionPolicy, error) {
	p, err := s.sessionSource.ReadSessionPolicy(ctx)
	if err != nil || p.Available(s.c.Now()) != nil {
		return auth.RestoreSessionPolicy{}, auth.ErrRestoreSession
	}
	return p, nil
}
func (s *CanonicalIngress) user(ctx context.Context, token string) (v1candidate.Identity, *auth.UserClaims, error) {
	p, err := s.policy(ctx)
	if err != nil {
		return v1candidate.Identity{}, nil, err
	}
	c, err := p.ValidateUser(token, s.c.Config.JWTUserSecret, s.c.Now())
	if err != nil {
		return v1candidate.Identity{}, nil, err
	}
	u, err := s.users.ByID(ctx, c.UserID)
	if err != nil {
		return u, nil, err
	}
	if s.c.ClosedTest != nil && (!u.TelegramID.Valid || !s.c.ClosedTest.allows(u.TelegramID.Int64)) {
		return u, nil, auth.ErrRestoreSession
	}
	denied, err := s.security.SecurityDenied(ctx, "user", u.ID.String())
	if err != nil || denied {
		return u, nil, auth.ErrRestoreSession
	}
	revoked, err := s.security.SessionRevokedAt(ctx, token, "user", u.ID.String(), c.SessionIssuedAt(), s.c.Now())
	if err != nil || revoked {
		return u, nil, auth.ErrRestoreSession
	}
	return u, c, nil
}
func (s *CanonicalIngress) rate(r *http.Request, key string, n int, window time.Duration) bool {
	return s.c.State.IncrementRateLimitContext(r.Context(), "canonical_auth:"+key, n, window)
}
func (s *CanonicalIngress) closedBrowserIdentity(ctx context.Context, email string) (v1candidate.Identity, bool) {
	id, ok := s.c.ClosedTest.browserTelegramID(email)
	if !ok {
		return v1candidate.Identity{}, false
	}
	u, err := s.users.ByTelegramID(ctx, id)
	if err != nil || !u.TelegramID.Valid || u.TelegramID.Int64 != id || !s.c.ClosedTest.allows(u.TelegramID.Int64) {
		return v1candidate.Identity{}, false
	}
	denied, err := s.security.SecurityDenied(ctx, "user", u.ID.String())
	if err != nil || denied {
		return v1candidate.Identity{}, false
	}
	return u, true
}
func sessionCookie(w http.ResponseWriter, token string, ttl time.Duration, mini bool) {
	mode := http.SameSiteLaxMode
	if mini {
		mode = http.SameSiteNoneMode
	}
	http.SetCookie(w, &http.Cookie{Name: "user_token", Value: token, Path: "/", HttpOnly: true, Secure: true, SameSite: mode, MaxAge: int(ttl / time.Second)})
}
func (s *CanonicalIngress) miniapp(w http.ResponseWriter, r *http.Request) {
	if s.c.Config.BotToken == "" {
		unavailable(w)
		return
	}
	if !s.rate(r, "miniip:"+httputil.GetRealIP(r), 30, time.Minute) {
		httputil.RespondError(w, 429, "rate_limited")
		return
	}
	var req struct {
		InitData string `json:"initData"`
	}
	if httputil.DecodeJSON(r, w, &req, 32768) != nil {
		httputil.RespondError(w, 400, "invalid_assertion")
		return
	}
	p, err := s.policy(r.Context())
	if err != nil {
		unavailable(w)
		return
	}
	now := s.c.Now()
	exchange := time.Duration(s.c.Config.TelegramExchangeTTLSeconds) * time.Second
	var tg *auth.TelegramUser
	if cookie, e := r.Cookie("user_token"); e == nil {
		u, c, e := s.user(r.Context(), cookie.Value)
		if e != nil {
			unauthorized(w)
			return
		}
		if c.SessionFamily != "" {
			resume, e := auth.ValidateTelegramAssertion(req.InitData, s.c.Config.BotToken, now, exchange, c.SessionFamily)
			if e == nil {
				if !u.TelegramID.Valid || u.TelegramID.Int64 != resume.ID || p.TelegramFresh(resume.AuthDate, now) != nil {
					unauthorized(w)
					return
				}
				if !s.c.ClosedTest.allows(resume.ID) {
					httputil.RespondError(w, 403, "closed_test_access_required")
					return
				}
				httputil.RespondJSON(w, 200, map[string]any{"success": true, "user_id": u.ID.String()})
				return
			}
			// Telegram can sign a new assertion on relaunch while the browser
			// still holds the previous cookie. Only a fresh assertion for the
			// same account can replace it.
			tg, err = auth.ValidateTelegramAssertion(req.InitData, s.c.Config.BotToken, now, exchange, "")
			if err != nil || !u.TelegramID.Valid || u.TelegramID.Int64 != tg.ID || tg.AuthDate.Before(c.SessionIssuedAt()) {
				unauthorized(w)
				return
			}
		}
	}
	if tg == nil {
		tg, err = auth.ValidateTelegramAssertion(req.InitData, s.c.Config.BotToken, now, exchange, "")
	}
	if err != nil || p.TelegramFresh(tg.AuthDate, now) != nil {
		unauthorized(w)
		return
	}
	if !s.c.ClosedTest.allows(tg.ID) {
		httputil.RespondError(w, 403, "closed_test_access_required")
		return
	}
	var u v1candidate.Identity
	var token string
	err = s.reader.WithCurrentEpoch(r.Context(), p.Epoch, now, func(ctx context.Context) error {
		var e error
		u, e = s.users.EnsureTelegram(ctx, tg.ID)
		if e != nil {
			return e
		}
		token, e = p.IssueMiniApp(s.c.Config.JWTUserSecret, u.ID, tg.Family, tg.AuthDate, now, time.Duration(s.c.Config.TelegramSessionTTLSeconds)*time.Second)
		if e != nil {
			return e
		}
		_, _, e = s.user(ctx, token)
		return e
	})
	if err != nil {
		unauthorized(w)
		return
	}
	sessionCookie(w, token, tg.AuthDate.Add(time.Duration(s.c.Config.TelegramSessionTTLSeconds)*time.Second).Sub(now), true)
	httputil.RespondJSON(w, 200, map[string]any{"success": true, "user_id": u.ID.String()})
}
func (s *CanonicalIngress) sendCode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
	}
	if httputil.DecodeJSON(r, w, &req, 4096) != nil {
		httputil.RespondError(w, 400, "invalid_email")
		return
	}
	email, err := v1candidate.CanonicalEmail(req.Email)
	if err != nil {
		httputil.RespondError(w, 400, "invalid_email")
		return
	}
	if s.c.ClosedTest != nil {
		if _, ok := s.closedBrowserIdentity(r.Context(), email); !ok {
			httputil.RespondError(w, 403, "public_registration_closed")
			return
		}
	}
	if s.c.OTP == nil {
		httputil.RespondError(w, 503, "email_delivery_unavailable")
		return
	}
	if !s.rate(r, "otpip:"+httputil.GetRealIP(r), 5, 5*time.Minute) || !s.rate(r, "otpemail:"+email, 3, 5*time.Minute) {
		httputil.RespondError(w, 429, "rate_limited")
		return
	}
	if s.c.OTP.Send(r.Context(), email) != nil {
		unavailable(w)
		return
	}
	httputil.RespondJSON(w, 200, map[string]bool{"success": true})
}
func (s *CanonicalIngress) verifyCode(w http.ResponseWriter, r *http.Request) {
	if !s.rate(r, "otpverify:"+httputil.GetRealIP(r), 15, 5*time.Minute) {
		httputil.RespondError(w, 429, "rate_limited")
		return
	}
	var req struct {
		Email string `json:"email"`
		Code  string `json:"code"`
	}
	if httputil.DecodeJSON(r, w, &req, 4096) != nil {
		httputil.RespondError(w, 400, "invalid_challenge")
		return
	}
	email, err := v1candidate.CanonicalEmail(req.Email)
	if err != nil {
		unauthorized(w)
		return
	}
	var closedUser v1candidate.Identity
	if s.c.ClosedTest != nil {
		var ok bool
		closedUser, ok = s.closedBrowserIdentity(r.Context(), email)
		if !ok {
			httputil.RespondError(w, 403, "public_registration_closed")
			return
		}
	}
	if s.c.OTP == nil {
		httputil.RespondError(w, 503, "email_delivery_unavailable")
		return
	}
	epoch, err := s.c.OTP.Verify(r.Context(), email, strings.TrimSpace(req.Code))
	if err != nil {
		unauthorized(w)
		return
	}
	p, err := s.policy(r.Context())
	if err != nil || p.Epoch != epoch {
		unavailable(w)
		return
	}
	var u v1candidate.Identity
	var token string
	err = s.reader.WithCurrentEpoch(r.Context(), epoch, s.c.Now(), func(ctx context.Context) error {
		var e error
		if s.c.ClosedTest != nil {
			u, e = s.users.ByID(ctx, closedUser.ID)
			if e != nil || !u.TelegramID.Valid || !s.c.ClosedTest.allows(u.TelegramID.Int64) || u.TelegramID.Int64 != closedUser.TelegramID.Int64 {
				return auth.ErrRestoreSession
			}
			denied, checkErr := s.security.SecurityDenied(ctx, "user", u.ID.String())
			if checkErr != nil || denied {
				return auth.ErrRestoreSession
			}
		} else {
			u, e = s.users.EnsureEmail(ctx, email)
			if e != nil {
				return e
			}
		}
		token, e = p.IssueUser(s.c.Config.JWTUserSecret, u.ID, email, s.c.Now(), 7*24*time.Hour)
		return e
	})
	if err != nil {
		unauthorized(w)
		return
	}
	sessionCookie(w, token, 7*24*time.Hour, false)
	httputil.RespondJSON(w, 200, map[string]bool{"success": true})
}
func (s *CanonicalIngress) profile(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie("user_token")
	if err != nil {
		unauthorized(w)
		return
	}
	u, claims, err := s.user(r.Context(), cookie.Value)
	if err != nil {
		unauthorized(w)
		return
	}
	terms, err := s.allocator.ReadTerms(r.Context(), u.ID.String())
	if err != nil {
		unavailable(w)
		return
	}
	view := service.ProfileView{User: service.UserDTO{ID: u.ID.String(), Email: u.Email.String, IsActive: u.State == "enabled", HasTelegram: u.TelegramID.Valid, OnboardingCompleted: u.OnboardingCompleted, DevicesCount: int(terms.Devices)}, StatusText: "Доступ не настроен"}
	view.HasBought = profileHasCurrentPaidPeriod(terms)
	view.User.AgreementsAccepted, view.TrialPending, err = s.consentStatus(r.Context(), u.ID.String())
	if err != nil {
		unavailable(w)
		return
	}
	if terms.SubscriptionExpiry != nil {
		view.User.ExpireAt = terms.SubscriptionExpiry.UTC().Format(time.RFC3339)
		view.StatusText = "Ожидает применения"
	}
	if s.orders != nil && s.subscription != nil {
		ctx := actor.WithContext(r.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: u.ID.String()})
		conditions, e := s.orders.Conditions(ctx, u.ID.String())
		if e != nil {
			unavailable(w)
			return
		}
		if e = s.publishProfileSubscription(ctx, &view, u.ID, claims.RestoreEpoch, conditions.DirectReady); e != nil {
			unavailable(w)
			return
		}
	}
	httputil.RespondJSON(w, 200, view)
}

// The legacy profile used tariff_id as a purchase marker. R1 has no such
// authority: classify the current period from its canonical source so paid
// access is never presented as a trial. A scheduled purchase must not change
// the classification of a currently active trial.
func profileHasCurrentPaidPeriod(terms v1candidate.EntitlementTerms) bool {
	return terms.Current != nil && terms.Current.Period.Source.Kind == "paid"
}

func (s *CanonicalIngress) logoutUser(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie("user_token")
	if err != nil {
		unauthorized(w)
		return
	}
	if _, _, err = s.user(r.Context(), cookie.Value); err != nil {
		unauthorized(w)
		return
	}
	if s.logout.Logout(r.Context(), "user", cookie.Value) != nil {
		unavailable(w)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "user_token", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteNoneMode, MaxAge: -1})
	httputil.RespondJSON(w, 200, map[string]bool{"success": true})
}
func (s *CanonicalIngress) staff(w http.ResponseWriter, r *http.Request, owner bool) (*repository.AdminUser, bool) {
	cookie, err := r.Cookie("admin_token")
	credential := ""
	if err == nil && cookie.Value != "" {
		credential = cookie.Value
	} else {
		var claims *auth.AdminClaims
		var serviceBearer bool
		credential, claims, serviceBearer = middleware.AdminServiceBearerClaims(r, s.c.Config, s.c.Config.JWTAdminSecret)
		if !serviceBearer || claims == nil {
			unauthorized(w)
			return nil, false
		}
	}
	p, err := s.policy(r.Context())
	if err != nil {
		unavailable(w)
		return nil, false
	}
	c, err := p.ValidateAdmin(credential, s.c.Config.JWTAdminSecret, s.c.Now())
	if err != nil {
		unauthorized(w)
		return nil, false
	}
	if c.MFASetupOnly && !mfaSetupScopeRequest(r) {
		http.Error(w, "MFA setup session is restricted", http.StatusForbidden)
		return nil, false
	}
	a, err := s.security.AdminUser.GetByID(r.Context(), c.ID)
	if err != nil {
		unauthorized(w)
		return nil, false
	}
	if c.MFASetupOnly {
		mfa, mfaErr := s.security.AdminMFA(r.Context(), a.ID)
		if mfaErr != nil || (mfa != nil && mfa.Enabled) {
			unauthorized(w)
			return nil, false
		}
	}
	principal := actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: strconv.Itoa(a.ID), Role: a.Role}
	if principal.Authorize(actor.Support, "") != nil {
		unauthorized(w)
		return nil, false
	}
	denied, err := s.security.AdminSecurityDenied(r.Context(), a.ID)
	if err != nil || denied {
		unauthorized(w)
		return nil, false
	}
	revoked, err := s.security.SessionRevokedAt(r.Context(), credential, "admin", strconv.Itoa(a.ID), c.SessionIssuedAt(), s.c.Now())
	if err != nil || revoked {
		unauthorized(w)
		return nil, false
	}
	if owner && principal.Authorize(actor.Owner, "") != nil {
		httputil.RespondError(w, 403, "actor_forbidden")
		return nil, false
	}
	return a, true
}
func (s *CanonicalIngress) adminMe(w http.ResponseWriter, r *http.Request) {
	a, ok := s.staff(w, r, false)
	if !ok {
		return
	}
	setup := s.initialSetup
	if cookie, err := r.Cookie("admin_token"); err == nil {
		if policy, err := s.policy(r.Context()); err == nil {
			if claims, err := policy.ValidateAdmin(cookie.Value, s.c.Config.JWTAdminSecret, s.c.Now()); err == nil {
				setup = setup || claims.MFASetupOnly
			}
		}
	}
	httputil.RespondJSON(w, 200, map[string]any{"id": a.ID, "login": a.Login, "name": a.Name, "role": a.Role, "initial_setup": setup})
}

// Informational price, never an invoice or proof of PSP/device capability.
func (s *CanonicalIngress) pricing(w http.ResponseWriter, r *http.Request) {
	devices := int64(catalog.IncludedDevices)
	if raw := r.URL.Query().Get("devices"); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			httputil.RespondError(w, 400, "invalid_device_selection")
			return
		}
		devices = v
	}
	amount, err := catalog.MonthlyAmountMinor(devices)
	if err != nil {
		httputil.RespondError(w, 400, "invalid_device_selection")
		return
	}
	httputil.RespondJSON(w, 200, map[string]any{"pricing": catalog.ApprovedMonthlyPricing(), "devices": devices, "amount_minor": amount, "checkout_available": false})
}
