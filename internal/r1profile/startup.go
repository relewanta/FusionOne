package r1profile

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"remnawave-fusion/internal/domain/actor"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lib/pq"
	tele "gopkg.in/telebot.v3"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/container"
	"remnawave-fusion/internal/cron"
	"remnawave-fusion/internal/db/v1candidate"
	apphttp "remnawave-fusion/internal/http"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/state"
)

// ErrStartup is deliberately safe to log: driver errors may contain a DSN.
var ErrStartup = errors.New("canonical_startup_unavailable")

// StartupConfig binds canonical storage/listener and optional authentication.
// Telegram tokens verify assertions only; no native/payment/bot sender is started.
type StartupConfig struct {
	DatabaseURL     string
	Port            string
	ShutdownTimeout time.Duration
	Auth            *CanonicalAuthConfig
	AuthRedisAddr   string
	Business        *BusinessConfig
	checkoutEnv     checkoutEnvironment
	Native          *StockNativeConfig
	// Canonical R1 Telegram sender. Incoming delivery is enabled only with the
	// explicit TelegramWebhook configuration; no legacy bot runtime is started.
	Telegram             *tele.Bot
	TelegramSendFailures *atomic.Uint64
	TelegramWebhook      *TelegramWebhookConfig
	ClosedTelegram       *ClosedTelegramConfig
	TestMillisecondStart bool
}

func LoadStartupConfig() (StartupConfig, error) {
	c := StartupConfig{DatabaseURL: os.Getenv("DATABASE_URL"), Port: os.Getenv("PORT"), ShutdownTimeout: 15 * time.Second}
	if c.Port == "" {
		c.Port = "8080"
	}
	port, err := strconv.Atoi(c.Port)
	if c.DatabaseURL == "" || err != nil || port < 1 || port > 65535 {
		return StartupConfig{}, ErrStartup
	}
	if addr := os.Getenv("R1_AUTH_REDIS_ADDR"); addr != "" {
		proxies, proxyErr := config.ParseTrustedProxyCIDRs(os.Getenv("TRUSTED_PROXY_CIDRS"))
		if proxyErr != nil {
			return StartupConfig{}, ErrStartup
		}
		skew, e := time.ParseDuration(os.Getenv("R1_VERIFIED_CLOCK_SKEW"))
		if e != nil || skew < 0 {
			return StartupConfig{}, ErrStartup
		}
		keys, e := config.LoadMFAKeyring()
		if e != nil {
			return StartupConfig{}, ErrStartup
		}
		exchange, session, e := config.TelegramSessionPolicy(os.Getenv("BOT_TOKEN"), os.Getenv("TELEGRAM_EXCHANGE_TTL_SECONDS"), os.Getenv("TELEGRAM_SESSION_TTL_SECONDS"))
		if e != nil {
			return StartupConfig{}, ErrStartup
		}
		smtpPort := 0
		if os.Getenv("SMTP_HOST") != "" {
			smtpPort, e = strconv.Atoi(os.Getenv("SMTP_PORT"))
			if e != nil || smtpPort < 1 || smtpPort > 65535 {
				return StartupConfig{}, ErrStartup
			}
		}
		serviceToken := os.Getenv("ADMIN_SERVICE_TOKEN")
		adminMFAOptionalLocal, mfaPolicyErr := config.ParseAdminMFAOptionalLocal(os.Getenv("ADMIN_MFA_OPTIONAL_LOCAL"))
		if mfaPolicyErr != nil {
			return StartupConfig{}, ErrStartup
		}
		serviceLogin := strings.TrimSpace(os.Getenv("ADMIN_SERVICE_LOGIN"))
		var serviceCIDRs []netip.Prefix
		if serviceToken != "" {
			if len(serviceToken) < 32 || serviceLogin == "" {
				return StartupConfig{}, ErrStartup
			}
			serviceCIDRs, e = config.ParseAdminServiceCIDRs(os.Getenv("ADMIN_SERVICE_ALLOWED_CIDRS"))
			if e != nil {
				return StartupConfig{}, ErrStartup
			}
		}

		c.AuthRedisAddr = addr
		c.Auth = &CanonicalAuthConfig{VerifiedSkew: &skew, Now: time.Now, Config: &config.Config{AdminMFAOptionalLocal: adminMFAOptionalLocal, TrustedProxyCIDRs: proxies, RedisURL: os.Getenv("REDIS_URL"), MetricsToken: os.Getenv("METRICS_TOKEN"), SupportUploadDailyMB: config.SupportUploadDailyLimitMB(), JWTAdminSecret: os.Getenv("JWT_ADMIN_SECRET"), JWTUserSecret: os.Getenv("JWT_USER_SECRET"), AdminServiceToken: serviceToken, AdminServiceLogin: serviceLogin, AdminServiceAllowedCIDRs: serviceCIDRs, MFAKeys: keys, BotToken: os.Getenv("BOT_TOKEN"), BotUsername: os.Getenv("BOT_USERNAME"), TelegramExchangeTTLSeconds: exchange, TelegramSessionTTLSeconds: session, UserDomain: os.Getenv("USER_DOMAIN"), AdminDomain: os.Getenv("ADMIN_DOMAIN"), MiniAppURL: os.Getenv("MINI_APP_URL"), PanelURL: os.Getenv("PANEL_URL"), APIToken: os.Getenv("API_TOKEN"), SMTPHost: os.Getenv("SMTP_HOST"), SMTPPort: smtpPort, SMTPUser: os.Getenv("SMTP_USER"), SMTPPass: os.Getenv("SMTP_PASS"), SMTPFrom: os.Getenv("SMTP_FROM"), LogLevel: os.Getenv("LOG_LEVEL"), LogDirectory: os.Getenv("FUSION_LOG_DIRECTORY"), LogReadAdminIDs: os.Getenv("FUSION_LOG_READ_ADMIN_IDS"), LogEraseAdminIDs: os.Getenv("FUSION_LOG_ERASE_ADMIN_IDS")}}
		if c.Auth.Config.BotToken != "" {
			c.Telegram, c.TelegramSendFailures, err = canonicalTelegramSenderWithFailures(c.Auth.Config.BotToken)
			if err != nil {
				return StartupConfig{}, ErrStartup
			}
		}
		if secret := os.Getenv("R1_BOT_WEBHOOK_SECRET"); secret != "" {
			webhook, webhookErr := parseTelegramWebhookConfig(secret, os.Getenv("BOT_USERNAME"), os.Getenv("USER_DOMAIN"), c.Auth.Config)
			if webhookErr != nil || c.Telegram == nil {
				return StartupConfig{}, ErrStartup
			}
			c.TelegramWebhook = webhook
			idText, _, _ := strings.Cut(c.Auth.Config.BotToken, ":")
			id, _ := strconv.ParseInt(idText, 10, 64)
			c.Telegram.Me = &tele.User{ID: id, Username: strings.TrimPrefix(os.Getenv("BOT_USERNAME"), "@"), IsBot: true}
		}
	}
	if os.Getenv("R1_BOT_WEBHOOK_SECRET") != "" && c.TelegramWebhook == nil {
		return StartupConfig{}, ErrStartup
	}
	if c.Auth != nil {
		// Owner-selected ordinary snapshot restore. This does not release any
		// persisted hold, rotate an epoch or acknowledge native writes.
		c.Auth.SnapshotRestore = true
	}
	c.checkoutEnv = checkoutEnvironment{
		merchant: os.Getenv("PLATEGA_MERCHANT_ID"), secret: os.Getenv("PLATEGA_SECRET"),
		payloadKeys: os.Getenv("R1_PLATEGA_PAYLOAD_KEYS"), simulatorSecret: os.Getenv("R1_PLATEGA_SIMULATOR_SECRET"),
	}
	if risk := os.Getenv("R1_STOCK_NATIVE_RISK"); risk != "" && os.Getenv("PANEL_URL") != "" && os.Getenv("API_TOKEN") != "" {
		c.Native = &StockNativeConfig{PanelURL: os.Getenv("PANEL_URL"), Token: os.Getenv("API_TOKEN"), AcceptedRisk: risk, FeedBaseURL: os.Getenv("SUB_BASE_URL")}
		if c.Auth == nil || c.Native.validate() != nil {
			return StartupConfig{}, ErrStartup
		}
	}
	return c, nil
}

// canonicalTelegramSender creates an outbound-only transport. Offline mode
// prevents Telebot's startup identity lookup; API calls happen only when an
// authorized R1 notification is actually delivered. No poller or webhook is
// configured here.
func canonicalTelegramSender(token string) (*tele.Bot, error) {
	bot, _, err := canonicalTelegramSenderWithFailures(token)
	return bot, err
}

func canonicalTelegramSenderWithFailures(token string) (*tele.Bot, *atomic.Uint64, error) {
	if strings.TrimSpace(token) == "" || strings.TrimSpace(token) != token {
		return nil, nil, ErrStartup
	}
	failures := &atomic.Uint64{}
	client := &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return ErrStartup }}
	bot, err := tele.NewBot(tele.Settings{Token: token, Offline: true, Synchronous: true, Client: client, OnError: func(error, tele.Context) { failures.Add(1) }})
	if err != nil {
		return nil, nil, err
	}
	return bot, failures, nil
}

func openPrimary(ctx context.Context, dsn string) (*sql.DB, error) {
	return openPrimaryWithBudget(ctx, dsn, primaryIOBudget)
}

func openPrimaryWithBudget(ctx context.Context, dsn string, budget time.Duration) (*sql.DB, error) {
	if dsn == "" {
		return nil, ErrStartup
	}
	connector, err := pq.NewConnector(dsn)
	if err != nil {
		return nil, ErrStartup
	}
	connector.Dialer(primaryDialer{ioBudget: budget})
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(5 * time.Minute)
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if db.PingContext(probe) != nil {
		db.Close()
		return nil, ErrStartup
	}
	return db, nil
}

func UpgradeCanonicalGuideMedia(ctx context.Context, migrationDSN, runtimeDSN string) error {
	role, err := postgresRole(runtimeDSN)
	if err != nil {
		return ErrStartup
	}
	db, err := openPrimary(ctx, migrationDSN)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	runtimeDB, err := openPrimary(ctx, runtimeDSN)
	if err != nil {
		return ErrStartup
	}
	defer runtimeDB.Close()
	var migrationTarget, runtimeTarget string
	query := `SELECT current_database()||'@'||COALESCE(inet_server_addr()::text,'')||':'||inet_server_port()`
	if err = db.QueryRowContext(ctx, query).Scan(&migrationTarget); err != nil {
		return ErrStartup
	}
	if err = runtimeDB.QueryRowContext(ctx, query).Scan(&runtimeTarget); err != nil || migrationTarget != runtimeTarget {
		return ErrStartup
	}
	if v1candidate.UpgradeGuideMedia(ctx, db, role) != nil {
		return ErrStartup
	}
	return nil
}

func postgresRole(dsn string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.User == nil {
		return "", ErrStartup
	}
	role := u.User.Username()
	if role == "" || len(role) > 63 {
		return "", ErrStartup
	}
	return role, nil
}

// UpgradeCanonicalFresh is explicit and only supports an exact pristine held
// schema. The startup path never invokes DDL or releases recovery state.
func UpgradeCanonicalFresh(ctx context.Context, dsn string) error {
	db, err := openPrimary(ctx, dsn)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	if v1candidate.UpgradeFreshSupport(ctx, db) != nil {
		return ErrStartup
	}
	return nil
}

func UpgradeCanonicalSubscription(ctx context.Context, dsn string) error {
	db, err := openPrimary(ctx, dsn)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	if v1candidate.UpgradeSubscriptionTokens(ctx, db) != nil {
		return ErrStartup
	}
	return nil
}

func UpgradeCanonicalPaymentTiming(ctx context.Context, dsn string) error {
	db, err := openPrimary(ctx, dsn)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	if v1candidate.UpgradePaymentTiming(ctx, db) != nil {
		return ErrStartup
	}
	return nil
}

func UpgradeCanonicalRefundTiming(ctx context.Context, dsn string) error {
	db, err := openPrimary(ctx, dsn)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	if v1candidate.UpgradeRefundTiming(ctx, db) != nil {
		return ErrStartup
	}
	return nil
}

// CheckCanonicalSchema performs no installation, migration or recovery change.
func CheckCanonicalSchema(ctx context.Context, dsn string) error {
	db, err := openPrimary(ctx, dsn)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	if v1candidate.Verify(ctx, db, v1candidate.Fingerprint()) != nil {
		return ErrStartup
	}
	return nil
}

func InstallCanonical(ctx context.Context, dsn string) error {
	db, err := openPrimary(ctx, dsn)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	if v1candidate.InstallFresh(ctx, db) != nil {
		return ErrStartup
	}
	sales, err := v1candidate.NewSalesStore(db, time.Now, nil)
	if err != nil {
		return ErrStartup
	}
	if _, err = sales.BeginRestore(ctx); err != nil {
		return ErrStartup
	}
	return nil
}

// RestoreCanonical establishes a NEW hold/epoch only on explicit offline
// invocation. There is no automatic release and no restore step on restart.
func RestoreCanonical(ctx context.Context, dsn string) error {
	db, err := openPrimary(ctx, dsn)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	if v1candidate.Verify(ctx, db, v1candidate.Fingerprint()) != nil {
		return ErrStartup
	}
	sales, err := v1candidate.NewSalesStore(db, time.Now, nil)
	if err != nil {
		return ErrStartup
	}
	if _, err = sales.BeginRestore(ctx); err != nil {
		return ErrStartup
	}
	return nil
}

// CompleteCanonicalSnapshot is host-only and never called by startup/HTTP.
// The operator supplies the checked snapshot hash and exact fresh-epoch revision;
// no automatic fallback may clear a hold after a partial or unknown restore.
func CompleteCanonicalSnapshot(ctx context.Context, dsn, epoch, revision, snapshotHash, acceptLoss string) error {
	if acceptLoss != "ordinary-snapshot-loss-accepted" {
		return ErrStartup
	}
	n, err := strconv.ParseInt(revision, 10, 64)
	if err != nil {
		return ErrStartup
	}
	db, err := openPrimary(ctx, dsn)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	if v1candidate.Verify(ctx, db, v1candidate.Fingerprint()) != nil {
		return ErrStartup
	}
	sales, err := v1candidate.NewSalesStore(db, time.Now, nil)
	if err != nil || sales.CompleteSnapshotRestore(ctx, epoch, n, snapshotHash) != nil {
		return ErrStartup
	}
	return nil
}

// ReleaseCanonicalMaintenanceHold is a host-only operator action. The evidence
// identifies the independently diagnosed maintenance event; sales stay paused.
func ReleaseCanonicalMaintenanceHold(ctx context.Context, dsn, epoch, revision, restoreAudit, evidence, acknowledgment string) error {
	if acknowledgment != "diagnosed-maintenance-hold-only" {
		return ErrStartup
	}
	n, err := strconv.ParseInt(revision, 10, 64)
	if err != nil {
		return ErrStartup
	}
	db, err := openPrimary(ctx, dsn)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	if v1candidate.Verify(ctx, db, v1candidate.Fingerprint()) != nil {
		return ErrStartup
	}
	sales, err := v1candidate.NewSalesStore(db, time.Now, nil)
	if err != nil || sales.ReleaseMaintenanceHold(ctx, epoch, n, restoreAudit, evidence) != nil {
		return ErrStartup
	}
	return nil
}

// Startup is a restricted canonical foundation, NOT a complete serving profile.
// Canonical auth is explicitly bound; business/channel/native consumers remain
// closed until supplied. The durable PG due producer is the only enabled job.
type Startup struct {
	db                        *sql.DB
	scheduler                 *cron.Scheduler
	server                    *http.Server
	auth                      *CanonicalIngress
	businessPolicyReady       bool
	ingress                   http.Handler
	metrics                   http.Handler
	closeExtra                func() error
	closedTelegram            *closedTelegram
	telegramWebhook           *telegramWebhook
	webhookRegistrationCancel context.CancelFunc
	webhookRegistrationDone   chan struct{}
	mailingWorker             interface {
		StartChecked() error
		Stop()
	}
}

func NewStartup(ctx context.Context, c StartupConfig) (*Startup, error) {
	stage := "input_validation"
	if ((c.Business != nil || c.Native != nil || c.Telegram != nil || c.TelegramWebhook != nil || c.ClosedTelegram != nil) && c.Auth == nil) || (c.ClosedTelegram != nil && (c.Telegram != nil || c.TelegramWebhook != nil)) || (c.TelegramWebhook != nil && (c.Telegram == nil || c.TelegramSendFailures == nil)) || c.Native.validate() != nil || ctx == nil || c.ShutdownTimeout <= 0 || c.ShutdownTimeout > time.Minute {
		return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
	}
	stage = "database_connect"
	db, err := openPrimary(ctx, c.DatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
	}
	success := false
	defer func() {
		if !success {
			db.Close()
		}
	}()
	var unsafe bool
	stage = "runtime_role_check"
	if err = db.QueryRowContext(ctx, `SELECT r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls OR EXISTS(SELECT 1 FROM pg_roles m WHERE m.rolname='fusion_migration' AND pg_has_role(session_user,m.oid,'MEMBER')) OR has_schema_privilege(current_user,'public','CREATE') OR has_database_privilege(current_user,current_database(),'CREATE') OR EXISTS(SELECT 1 FROM pg_namespace WHERE nspname='public' AND nspowner=r.oid) OR EXISTS(SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relowner=r.oid) FROM pg_roles r WHERE rolname=current_user`).Scan(&unsafe); err != nil || unsafe {
		return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
	}
	stage = "schema_fingerprint"
	if v1candidate.VerifyCurrent(ctx, db) != nil {
		return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
	}
	if c.Native != nil && len(c.Native.BypassSquads) == 0 {
		stage = "native_bypass_mapping"
		native := *c.Native
		native.BypassSquads, err = readStockBypassSquads(ctx, db)
		if err != nil || native.validate() != nil {
			return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
		}
		c.Native = &native
	}
	if c.Auth != nil && c.Business == nil {
		stage = "business_settings"
		c.Business, err = loadBusinessSettings(ctx, repository.New(db).Settings, c.checkoutEnv)
		if err != nil {
			return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
		}
		if c.Business != nil && c.Business.Checkout != nil && (c.Business.Checkout.Live || c.Business.Checkout.LiveReadOnly) {
			if c.Auth.Config == nil {
				return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
			}
			authConfig, cfg := *c.Auth, *c.Auth.Config
			cfg.PlategaMID, cfg.PlategaSecret = c.checkoutEnv.merchant, c.checkoutEnv.secret
			authConfig.Config = &cfg
			c.Auth = &authConfig
		}
	}
	stage = "recovery_epoch"
	var epoch string
	if db.QueryRowContext(ctx, `SELECT restore_epoch::text FROM security_recovery_state WHERE singleton`).Scan(&epoch) != nil {
		return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
	}
	now := func() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }
	var nonpaid v1candidate.NonpaidAuthority
	if c.Auth != nil {
		nonpaid = canonicalPromoNonpaid{now: now}
	}
	stage = "period_allocator"
	allocator, err := v1candidate.NewPeriodAllocator(ctx, db, now, nonpaid, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
	}
	if c.Native != nil {
		allocator.EnableMillisecondStart()
	}
	if c.TestMillisecondStart {
		if c.Auth == nil || c.Auth.ClosedTest == nil || allocator.EnableTestMillisecondStart(ctx) != nil {
			return nil, fmt.Errorf("%w: stage=test_millisecond_start", ErrStartup)
		}
	}
	stage = "native_driver"
	driver, nativeReader, err := stockNativeDriver(db, c.Native, c.Auth, now)
	if err != nil {
		return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
	}
	stage = "vpn_queue"
	queue, err := v1candidate.NewVPNQueue(ctx, allocator, v1candidate.VPNQueuePolicy{Lease: 30 * time.Second, RetryDelay: time.Minute, AcceptStockObservations: c.Native != nil}, driver)
	if err != nil {
		return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
	}
	stage = "subscription_transitions"
	transitions, err := v1candidate.NewTransitionProcessor(allocator)
	if err != nil {
		return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
	}
	stage = "scheduler_configuration"
	scheduler := cron.NewScheduler(nil, nil, nil, nil, nil)
	if scheduler.SetR1Transitions(transitions, queue) != nil {
		return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
	}
	// Source catch-up needs a primary hold check, not assertion/JWT clock policy.
	// This profile issues no sessions and deliberately makes no skew assumption.
	if c.Native != nil {
		stage = "restore_session_scheduler"
		if scheduler.SetR1RestoreSessions(nativeReader, now) != nil {
			return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
		}
		provision, e := stockInitialProvisioner(queue, nativeReader, c.Native)
		if e != nil || scheduler.SetR1InitialProvisioning(provision) != nil {
			return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
		}
	} else if scheduler.SetR1SourceFence(transitions, func(ctx context.Context, apply func(context.Context) error) error {
		return withCanonicalSources(ctx, db, apply)
	}) != nil {
		return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
	}
	s := &Startup{db: db, scheduler: scheduler, businessPolicyReady: businessCapabilitiesKnown(c.Business)}
	if c.Auth != nil {
		stage = "auth_key_policy"
		authConfig := *c.Auth
		authConfig.NativeQueue = queue
		scheduler.SetManagedLogs(authConfig.Logs)
		if c.Business != nil && c.Business.Checkout != nil {
			secret := c.Business.Checkout.Secret
			if authConfig.Config != nil && (c.Business.Checkout.Live || c.Business.Checkout.LiveReadOnly) {
				secret = authConfig.Config.PlategaSecret
			}
			if authConfig.Config == nil || authConfig.Config.MFAKeys == nil || !authConfig.Config.MFAKeys.IndependentFrom(secret) {
				return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
			}
			if token := authConfig.Config.MetricsToken; len(token) >= 32 && token == secret {
				return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
			}
			for _, key := range c.Business.Checkout.PayloadKeys {
				if !authConfig.Config.MFAKeys.IndependentFrom(string(key), base64.StdEncoding.EncodeToString(key)) {
					return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
				}
				if bytes.Equal(key, []byte(secret)) || base64.StdEncoding.EncodeToString(key) == secret {
					return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
				}
				for _, other := range []string{authConfig.Config.JWTAdminSecret, authConfig.Config.JWTUserSecret, authConfig.Config.SMTPPass, authConfig.Config.BotToken, authConfig.Config.MetricsToken} {
					if other != "" && (bytes.Equal(key, []byte(other)) || base64.StdEncoding.EncodeToString(key) == other || secret == other) {
						return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
					}
				}
			}
		}
		if authConfig.State == nil {
			if c.AuthRedisAddr == "" {
				return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
			}
			sm := state.New(c.AuthRedisAddr)
			authConfig.State = sm
			s.closeExtra = sm.Client().Close
		}
		if authConfig.State.Client() == nil {
			return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
		}
		// Redis health gates readiness and auth operations, not PostgreSQL due
		// work. A cold start must still reconcile already-paid source boundaries.
		{
			stage = "canonical_ingress_construction"
			var ingress *CanonicalIngress
			ingress, err = NewCanonicalIngress(ctx, db, allocator, authConfig)
			if err == nil {
				stage = "canonical_ingress_bindings"
				if ingress.mailingWorker != nil {
					s.mailingWorker = ingress.mailingWorker
				}
				priorClose := s.closeExtra
				s.closeExtra = func() error {
					var prior error
					if priorClose != nil {
						prior = priorClose()
					}
					return errors.Join(prior, ingress.closeMailingQueue())
				}
			}
			if err == nil && c.Native != nil && c.Native.FeedBaseURL != "" {
				ingress.nativeFeed = true
			}
			if err == nil {
				err = scheduler.SetR1SupportFiles(func(ctx context.Context) error {
					ctx = actor.WithContext(ctx, actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: "support-file-gc"})
					_, err := ingress.support.CollectR1SupportFiles(ctx)
					return err
				})
				if err == nil && c.Native != nil {
					var quota *v1candidate.QuotaRuntime
					quota, err = ingress.bindStockQuota(ctx, queue, c.Native)
					if err == nil && quota != nil {
						err = scheduler.SetR1Quota(quota)
					}
				}
				if err == nil && c.Native != nil && c.Business != nil && c.Business.StockCredentialReissue {
					err = ingress.bindStockCredentials(queue, c.Native)
				}
				if err == nil && (c.Business != nil || ingress.nativeFeed) {
					err = ingress.bindBusiness(ctx, c.Business)
				}
				if err == nil {
					var notificationTicks []func(context.Context) error
					if ingress.customerNotifications != nil {
						notificationTicks = append(notificationTicks, func(ctx context.Context) error {
							queueErr := ingress.security.QueueCustomerNotifications(ctx)
							deliveryErr := ingress.customerNotifications.Process(ctx)
							return errors.Join(queueErr, deliveryErr)
						})
					}
					if delivery := newCanonicalSupportReplyDelivery(db, authConfig.Config, now); delivery != nil {
						notificationTicks = append(notificationTicks, delivery.Tick)
					}
					if len(notificationTicks) > 0 {
						err = scheduler.SetR1Notifications(func(ctx context.Context) error {
							var combined error
							for _, tick := range notificationTicks {
								combined = errors.Join(combined, tick(ctx))
							}
							return combined
						})
					}
				}
				if err == nil {
					err = scheduler.SetR1Benefits(ingress.benefits)
				}
				if err == nil && ingress.nativeFeed {
					err = ingress.bindNativeFeed(queue, c.Native)
				}
				if err == nil && c.Native != nil && len(c.Native.BypassSquads) > 0 {
					var guard *v1candidate.InboundGuard
					guard, err = stockInboundGuard(allocator, c.Native)
					if err == nil {
						err = scheduler.SetR1InboundSafety(guard)
					}
				}
				if err == nil {
					if c.ClosedTelegram != nil {
						s.closedTelegram, err = newClosedTelegram(ctx, db, c.ClosedTelegram, &authConfig, nil)
						if err == nil {
							err = ingress.RegisterCanonicalBot(s.closedTelegram.bot)
						}
					}
				}
				if err == nil {
					if c.Telegram != nil {
						err = ingress.RegisterCanonicalBot(c.Telegram)
					}
				}
				if err == nil && c.TelegramWebhook != nil {
					s.telegramWebhook, err = newTelegramWebhook(ctx, db, authConfig.State.Client(), c.Telegram, c.TelegramSendFailures, c.TelegramWebhook)
				}
				if err == nil {
					if ingress.finance != nil {
						err = scheduler.SetR1Finance(ingress.finance)
					}
					if err == nil {
						s.auth = ingress
						s.ingress = ingress.Handler()
						metricsConfig := *authConfig.Config
						metricsRoutes := http.NewServeMux()
						apphttp.RegisterPrivateMetrics(metricsRoutes, &container.Container{Config: &metricsConfig, State: authConfig.State, OperationalMetrics: queue})
						s.metrics = metricsRoutes
					}
				}
			}
		}
		if err != nil {
			if s.closedTelegram != nil {
				s.closedTelegram.Close()
			}
			if s.telegramWebhook != nil {
				s.telegramWebhook.Close()
			}
			if s.closeExtra != nil {
				s.closeExtra()
			}
			return nil, fmt.Errorf("%w: stage=%s", ErrStartup, stage)
		}
	}
	s.server = &http.Server{Addr: net.JoinHostPort("", c.Port), Handler: s.handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Minute, WriteTimeout: 5 * time.Minute, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 32 * 1024}
	success = true
	return s, nil
}

func (s *Startup) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.URL.Path == "/livez" && r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]string{"runtime": "r1", "status": "alive"})
			return
		}
		if r.URL.Path == "/readyz" {
			s.serveReadiness(w, r)
			return
		}
		if r.URL.Path == "/metrics" {
			if s.metrics == nil {
				http.NotFound(w, r)
			} else {
				s.metrics.ServeHTTP(w, r)
			}
			return
		}
		if s.closedTelegram != nil && r.URL.Path == closedTelegramPath {
			s.closedTelegram.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == telegramWebhookPath {
			if s.telegramWebhook == nil {
				http.Error(w, "telegram_webhook_unavailable", http.StatusServiceUnavailable)
				return
			}
			s.telegramWebhook.ServeHTTP(w, r)
			return
		}
		if s.ingress != nil {
			s.ingress.ServeHTTP(w, r)
			return
		}
		// A running process with held/unbound consumers is NOT ready for business.
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]any{"runtime": "r1", "ready": false, "reason": "canonical_consumers_unavailable"})
	})
}

// Run owns listener + workers and drains ingress before workers and DB. An
// unexpected listener failure cancels the same root and cannot leave jobs alive.
func (s *Startup) Run(ctx context.Context, shutdown time.Duration) error {
	if ctx == nil || shutdown <= 0 || shutdown > time.Minute {
		s.close()
		return ErrStartup
	}
	root, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := func(ctx context.Context) error {
		if s.webhookRegistrationCancel != nil {
			s.webhookRegistrationCancel()
		}
		if s.webhookRegistrationDone != nil {
			select {
			case <-s.webhookRegistrationDone:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return s.server.Shutdown(ctx)
	}
	life, err := NewLifecycle(s.scheduler, shutdown, stop, nil, s.close)
	if err != nil {
		s.close()
		return ErrStartup
	}
	served := make(chan error, 1)
	serveStarted := false
	err = life.RunWithStart(root, func() error {
		if s.mailingWorker != nil {
			if err := s.mailingWorker.StartChecked(); err != nil {
				return ErrStartup
			}
		}
		listener, listenErr := net.Listen("tcp", s.server.Addr)
		if listenErr != nil {
			return ErrStartup
		}
		go func() { served <- s.server.Serve(listener); cancel() }()
		serveStarted = true
		if s.telegramWebhook != nil {
			registrationCtx, registrationCancel := context.WithCancel(root)
			s.webhookRegistrationCancel = registrationCancel
			s.webhookRegistrationDone = make(chan struct{})
			go func() {
				defer close(s.webhookRegistrationDone)
				retryTelegramWebhookRegistration(registrationCtx, s.telegramWebhook.Register, time.Second, 30*time.Second)
			}()
		}
		return nil
	})
	// Shutdown may time out on active connections: force close only our listener.
	_ = s.server.Close()
	var serveErr error
	if serveStarted {
		serveErr = <-served
	}
	if err != nil || (serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed)) {
		return ErrStartup
	}
	return nil
}

func (s *Startup) close() error {
	var extra error
	if s.mailingWorker != nil {
		s.mailingWorker.Stop()
	}
	if s.closedTelegram != nil {
		extra = s.closedTelegram.Close()
	}
	if s.telegramWebhook != nil {
		extra = errors.Join(extra, s.telegramWebhook.Close())
	}
	if s.closeExtra != nil {
		extra = errors.Join(extra, s.closeExtra())
	}
	return errors.Join(extra, s.db.Close())
}

// Only the local PG due producer may run under this shared recovery fence.
// Never invoke native/payment/channel callbacks or policy writers inside apply.
func withCanonicalSources(ctx context.Context, db *sql.DB, apply func(context.Context) error) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return ErrStartup
	}
	defer conn.Close()
	tx, err := conn.BeginTx(context.WithoutCancel(ctx), nil)
	if err != nil {
		return ErrStartup
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended('fusion:inbound-policy',0))`); err != nil {
		return ErrStartup
	}
	var available bool
	if tx.QueryRowContext(ctx, `SELECT NOT recovery_hold AND restore_epoch<>'00000000-0000-0000-0000-000000000000'::uuid AND restore_completed_at IS NOT NULL AND restore_completed_at<=clock_timestamp() FROM security_recovery_state WHERE singleton`).Scan(&available) != nil || !available {
		return ErrStartup
	}
	return apply(ctx)
}

func UpgradeCanonicalCallbackStatuses(ctx context.Context, dsn string) error {
	db, err := openPrimary(ctx, dsn)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	if v1candidate.UpgradeCallbackStatuses(ctx, db) != nil {
		return ErrStartup
	}
	return nil
}

func UpgradeCanonicalFinanceSettings(ctx context.Context, dsn string) error {
	db, err := openPrimary(ctx, dsn)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	if v1candidate.UpgradeFinanceSettings(ctx, db) != nil {
		return ErrStartup
	}
	return nil
}

func UpgradeCanonicalActivationSource(ctx context.Context, dsn string) error {
	db, err := openPrimary(ctx, dsn)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	if v1candidate.UpgradeActivationSource(ctx, db) != nil {
		return ErrStartup
	}
	return nil
}

func UpgradeCanonicalBenefitLimits(ctx context.Context, dsn string) error {
	db, err := openPrimary(ctx, dsn)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	if v1candidate.UpgradeBenefitLimits(ctx, db) != nil {
		return ErrStartup
	}
	return nil
}

func UpgradeCanonicalFrontendAdmin(ctx context.Context, migrationDSN, runtimeDSN string) error {
	role, err := postgresRole(runtimeDSN)
	if err != nil {
		return ErrStartup
	}
	db, err := openPrimary(ctx, migrationDSN)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	runtimeDB, err := openPrimary(ctx, runtimeDSN)
	if err != nil {
		return ErrStartup
	}
	defer runtimeDB.Close()
	var migrationTarget, runtimeTarget string
	query := `SELECT current_database()||'@'||COALESCE(inet_server_addr()::text,'')||':'||inet_server_port()`
	if err = db.QueryRowContext(ctx, query).Scan(&migrationTarget); err != nil {
		return ErrStartup
	}
	if err = runtimeDB.QueryRowContext(ctx, query).Scan(&runtimeTarget); err != nil || migrationTarget != runtimeTarget {
		return ErrStartup
	}
	if v1candidate.UpgradeFrontendAdmin(ctx, db, role) != nil {
		return ErrStartup
	}
	return nil
}

func UpgradeCanonicalSupportDelivery(ctx context.Context, migrationDSN, runtimeDSN string) error {
	role, err := postgresRole(runtimeDSN)
	if err != nil {
		return ErrStartup
	}
	db, err := openPrimary(ctx, migrationDSN)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	runtimeDB, err := openPrimary(ctx, runtimeDSN)
	if err != nil {
		return ErrStartup
	}
	defer runtimeDB.Close()
	var migrationTarget, runtimeTarget string
	query := `SELECT current_database()||'@'||COALESCE(inet_server_addr()::text,'')||':'||inet_server_port()`
	if err = db.QueryRowContext(ctx, query).Scan(&migrationTarget); err != nil {
		return ErrStartup
	}
	if err = runtimeDB.QueryRowContext(ctx, query).Scan(&runtimeTarget); err != nil || migrationTarget != runtimeTarget {
		return ErrStartup
	}
	if v1candidate.UpgradeSupportDelivery(ctx, db, role) != nil {
		return ErrStartup
	}
	return nil
}

func UpgradeCanonicalOperationLeases(ctx context.Context, migrationDSN, runtimeDSN string) error {
	role, err := postgresRole(runtimeDSN)
	if err != nil {
		return ErrStartup
	}
	db, err := openPrimary(ctx, migrationDSN)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	runtimeDB, err := openPrimary(ctx, runtimeDSN)
	if err != nil {
		return ErrStartup
	}
	defer runtimeDB.Close()
	var migrationTarget, runtimeTarget string
	query := `SELECT current_database()||'@'||COALESCE(inet_server_addr()::text,'')||':'||inet_server_port()`
	if err = db.QueryRowContext(ctx, query).Scan(&migrationTarget); err != nil {
		return ErrStartup
	}
	if err = runtimeDB.QueryRowContext(ctx, query).Scan(&runtimeTarget); err != nil || migrationTarget != runtimeTarget {
		return ErrStartup
	}
	if v1candidate.UpgradeOperationLeases(ctx, db, role) != nil {
		return ErrStartup
	}
	return nil
}

func UpgradeCanonicalOwnerMFARecovery(ctx context.Context, migrationDSN, runtimeDSN string) error {
	role, err := postgresRole(runtimeDSN)
	if err != nil {
		return ErrStartup
	}
	db, err := openPrimary(ctx, migrationDSN)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	runtimeDB, err := openPrimary(ctx, runtimeDSN)
	if err != nil {
		return ErrStartup
	}
	defer runtimeDB.Close()
	var migrationTarget, runtimeTarget string
	query := `SELECT current_database()||'@'||COALESCE(inet_server_addr()::text,'')||':'||inet_server_port()`
	if err = db.QueryRowContext(ctx, query).Scan(&migrationTarget); err != nil {
		return ErrStartup
	}
	if err = runtimeDB.QueryRowContext(ctx, query).Scan(&runtimeTarget); err != nil || migrationTarget != runtimeTarget {
		return ErrStartup
	}
	if v1candidate.UpgradeOwnerMFARecovery(ctx, db, role) != nil {
		return ErrStartup
	}
	return nil
}

func UpgradeCanonicalBusinessSettings(ctx context.Context, dsn string) error {
	db, err := openPrimary(ctx, dsn)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	if v1candidate.UpgradeBusinessSettings(ctx, db) != nil {
		return ErrStartup
	}
	return nil
}

func UpgradeCanonicalActivePaymentAttemptFence(ctx context.Context, migrationDSN, runtimeDSN string) error {
	role, err := postgresRole(runtimeDSN)
	if err != nil {
		return ErrStartup
	}
	db, err := openPrimary(ctx, migrationDSN)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	runtimeDB, err := openPrimary(ctx, runtimeDSN)
	if err != nil {
		return ErrStartup
	}
	defer runtimeDB.Close()
	var migrationTarget, runtimeTarget string
	query := `SELECT current_database()||'@'||COALESCE(inet_server_addr()::text,'')||':'||inet_server_port()`
	if err = db.QueryRowContext(ctx, query).Scan(&migrationTarget); err != nil {
		return ErrStartup
	}
	if err = runtimeDB.QueryRowContext(ctx, query).Scan(&runtimeTarget); err != nil || migrationTarget != runtimeTarget {
		return ErrStartup
	}
	if v1candidate.UpgradeActivePaymentAttemptFence(ctx, db, role) != nil {
		return ErrStartup
	}
	return nil
}

func UpgradeCanonicalTariffDeviceIndependence(ctx context.Context, migrationDSN, runtimeDSN string) error {
	role, err := postgresRole(runtimeDSN)
	if err != nil {
		return ErrStartup
	}
	db, err := openPrimary(ctx, migrationDSN)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	runtimeDB, err := openPrimary(ctx, runtimeDSN)
	if err != nil {
		return ErrStartup
	}
	defer runtimeDB.Close()
	var migrationTarget, runtimeTarget string
	query := `SELECT current_database()||'@'||COALESCE(inet_server_addr()::text,'')||':'||inet_server_port()`
	if err = db.QueryRowContext(ctx, query).Scan(&migrationTarget); err != nil {
		return ErrStartup
	}
	if err = runtimeDB.QueryRowContext(ctx, query).Scan(&runtimeTarget); err != nil || migrationTarget != runtimeTarget {
		return ErrStartup
	}
	if v1candidate.UpgradeTariffDeviceIndependence(ctx, db, role) != nil {
		return ErrStartup
	}
	return nil
}

// UpgradeCanonicalOwnerMFARecoveryACL is an explicit least-privilege repair.
// It changes no rows or schema and requires the exact verified canonical
// schema on both migration and runtime connections.
func UpgradeCanonicalOwnerMFARecoveryACL(ctx context.Context, migrationDSN, runtimeDSN string) error {
	db, err := openPrimary(ctx, migrationDSN)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	runtimeDB, err := openPrimary(ctx, runtimeDSN)
	if err != nil {
		return ErrStartup
	}
	defer runtimeDB.Close()
	var migrationTarget, runtimeTarget string
	query := `SELECT current_database()||'@'||COALESCE(inet_server_addr()::text,'')||':'||inet_server_port()`
	if err = db.QueryRowContext(ctx, query).Scan(&migrationTarget); err != nil {
		return ErrStartup
	}
	if err = runtimeDB.QueryRowContext(ctx, query).Scan(&runtimeTarget); err != nil || migrationTarget != runtimeTarget {
		return ErrStartup
	}
	if v1candidate.RestrictOwnerMFARecoveryReadOnlyRoles(ctx, db) != nil {
		return ErrStartup
	}
	return nil
}
