package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/netip"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
	"remnawave-fusion/internal/auth"
)

type Config struct {
	LogDirectory               string
	LogReadAdminIDs            string
	LogEraseAdminIDs           string
	ActivityRetentionDays      int
	TelegramExchangeTTLSeconds int
	TelegramSessionTTLSeconds  int
	MFAKeys                    *auth.MFAKeyring
	TrustedProxyCIDRs          []netip.Prefix
	AdminServiceToken          string
	AdminServiceLogin          string
	AdminServiceAllowedCIDRs   []netip.Prefix
	AdminMFAOptionalLocal      bool
	MetricsToken               string
	MigrationDatabaseURL       string
	SupportUploadDailyMB       int
	RedisURL                   string
	BotToken                   string
	BotUsername                string
	SupportBotToken            string
	AdminPassword              string
	PanelURL                   string
	APIToken                   string
	SubBaseURL                 string
	SupportGroupID             int64
	PlategaMID                 string
	PlategaSecret              string
	Port                       string
	WebhookDomain              string
	UserDomain                 string
	LandingDomain              string
	AdminDomain                string
	MiniAppURL                 string
	WebhookSecret              string
	DatabaseURL                string
	AppURLiOS                  string
	AppURLAndroid              string
	AppURLWin                  string
	AppURLMac                  string
	PrivacyURL                 string
	TermsURL                   string
	RulesURL                   string
	LangFile                   string
	TrialDays                  int
	Socks5Proxy                string
	JWTAdminSecret             string
	JWTUserSecret              string
	LogLevel                   string
	DBMaxOpenConns             int
	DBMaxIdleConns             int
	DBOperationalReserve       int
	WorkerConcurrency          int

	SMTPHost string
	SMTPPort int
	SMTPUser string
	SMTPPass string
	SMTPFrom string
}

func getEnvInt(key string, def int) int {
	if val := os.Getenv(key); val != "" {
		if i, err := strconv.Atoi(val); err == nil {
			return i
		}
	}
	return def
}

func trustedProxyCIDRs(raw string) []netip.Prefix {
	prefixes, err := ParseTrustedProxyCIDRs(raw)
	if err != nil {
		panic(err.Error())
	}
	return prefixes
}

// ParseTrustedProxyCIDRs shares the existing explicit-proxy policy across entrypoints.
func ParseTrustedProxyCIDRs(raw string) ([]netip.Prefix, error) {
	if strings.TrimSpace(raw) == "" {
		raw = "127.0.0.1/32,::1/128"
	}
	var prefixes []netip.Prefix
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		prefix, err := netip.ParsePrefix(part)
		if err != nil {
			if addr, addrErr := netip.ParseAddr(part); addrErr == nil {
				addr = addr.Unmap()
				prefix, err = netip.PrefixFrom(addr, addr.BitLen()), nil
			}
		}
		if err != nil || prefix.Bits() == 0 {
			return nil, errors.New("TRUSTED_PROXY_CIDRS must contain explicit proxy IPs or restricted CIDRs")
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, nil
}

// ParseAdminMFAOptionalLocal is deliberately strict; the development exception
// is opt-in and must never be enabled by an unrecognised environment value.
func ParseAdminMFAOptionalLocal(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "false":
		return false, nil
	case "true":
		return true, nil
	default:
		return false, errors.New("ADMIN_MFA_OPTIONAL_LOCAL must be true or false")
	}
}

// ParseAdminServiceCIDRs accepts only loopback/private/link-local source ranges.
func ParseAdminServiceCIDRs(raw string) ([]netip.Prefix, error) {
	prefixes, err := ParseTrustedProxyCIDRs(raw)
	if err != nil {
		return nil, err
	}
	for _, prefix := range prefixes {
		addr := prefix.Addr().Unmap()
		if !(addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast()) {
			return nil, errors.New("ADMIN_SERVICE_ALLOWED_CIDRS must be private, loopback, or link-local")
		}
	}
	return prefixes, nil
}

func Load() *Config {
	_ = godotenv.Load()
	adminMFAOptionalLocal, err := ParseAdminMFAOptionalLocal(os.Getenv("ADMIN_MFA_OPTIONAL_LOCAL"))
	if err != nil {
		panic(err.Error())
	}

	supportGroupID, _ := strconv.ParseInt(os.Getenv("SUPPORT_GROUP_ID"), 10, 64)
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		redisURL = "redis:6379"
	}

	adminPwd := os.Getenv("ADMIN_PASSWORD")
	if err := ValidateBootstrapPassword(adminPwd); err != nil {
		panic(err.Error())
	}

	langFile := os.Getenv("LANG_FILE")
	if langFile == "" {
		langFile = "./ru.json"
	}

	jwtAdminSecret := os.Getenv("JWT_ADMIN_SECRET")
	jwtUserSecret := os.Getenv("JWT_USER_SECRET")
	if len(jwtAdminSecret) < 32 || len(jwtUserSecret) < 32 || jwtAdminSecret == jwtUserSecret {
		panic("CRITICAL SECURITY ERROR: JWT_ADMIN_SECRET and JWT_USER_SECRET are missing in .env! They must be set to prevent unauthorized access.")
	}

	mfaKeys, err := LoadMFAKeyring()
	if err != nil {
		panic("MFA key configuration invalid; explicit independent versioned keys required")
	}
	if !mfaKeys.IndependentFrom(jwtAdminSecret, jwtUserSecret) {
		panic("MFA and JWT keys must be independent")
	}

	miniAppURL := os.Getenv("MINI_APP_URL")
	if miniAppURL == "" {
		miniAppURL = strings.TrimSuffix(os.Getenv("USER_DOMAIN"), "/") + "/app/"
	}

	webhookSecret := os.Getenv("WEBHOOK_SECRET")
	if webhookSecret == "" && os.Getenv("WEBHOOK_DOMAIN") != "" && strings.TrimSpace(os.Getenv("BOT_TOKEN")) != "" {
		derived := sha256.Sum256([]byte("fusion-telegram-webhook:" + os.Getenv("BOT_TOKEN")))
		webhookSecret = hex.EncodeToString(derived[:])
	}

	exchangeTTL, sessionTTL, err := TelegramSessionPolicy(os.Getenv("BOT_TOKEN"), os.Getenv("TELEGRAM_EXCHANGE_TTL_SECONDS"), os.Getenv("TELEGRAM_SESSION_TTL_SECONDS"))
	if err != nil {
		panic(err.Error())
	}
	retention, err := ActivityRetentionPolicy(os.Getenv("ACTIVITY_RETENTION_DAYS"))
	if err != nil {
		panic(err.Error())
	}
	dbOpen, dbIdle, dbReserve := loadDBPoolSettings()
	serviceToken := os.Getenv("ADMIN_SERVICE_TOKEN")
	serviceLogin := strings.TrimSpace(os.Getenv("ADMIN_SERVICE_LOGIN"))
	var serviceCIDRs []netip.Prefix
	if serviceToken != "" {
		if len(serviceToken) < 32 || serviceLogin == "" {
			panic("ADMIN_SERVICE_TOKEN and ADMIN_SERVICE_LOGIN must be configured together")
		}
		var serviceCIDRErr error
		serviceCIDRs, serviceCIDRErr = ParseAdminServiceCIDRs(os.Getenv("ADMIN_SERVICE_ALLOWED_CIDRS"))
		if serviceCIDRErr != nil {
			panic(serviceCIDRErr.Error())
		}
	}
	return &Config{
		AdminMFAOptionalLocal:      adminMFAOptionalLocal,
		ActivityRetentionDays:      retention,
		TelegramExchangeTTLSeconds: exchangeTTL, TelegramSessionTTLSeconds: sessionTTL,
		MFAKeys:                  mfaKeys,
		TrustedProxyCIDRs:        trustedProxyCIDRs(os.Getenv("TRUSTED_PROXY_CIDRS")),
		MetricsToken:             os.Getenv("METRICS_TOKEN"),
		AdminServiceToken:        serviceToken,
		AdminServiceLogin:        serviceLogin,
		AdminServiceAllowedCIDRs: serviceCIDRs,
		RedisURL:                 redisURL,
		BotToken:                 os.Getenv("BOT_TOKEN"),
		BotUsername:              os.Getenv("BOT_USERNAME"),
		SupportBotToken:          os.Getenv("SUPPORT_BOT_TOKEN"),
		AdminPassword:            adminPwd,
		PanelURL:                 os.Getenv("PANEL_URL"),
		APIToken:                 os.Getenv("API_TOKEN"),
		SubBaseURL:               strings.TrimSuffix(os.Getenv("SUB_BASE_URL"), "/"),
		SupportGroupID:           supportGroupID,
		PlategaMID:               os.Getenv("PLATEGA_MERCHANT_ID"),
		PlategaSecret:            os.Getenv("PLATEGA_SECRET"),
		Port:                     port,
		WebhookDomain:            strings.TrimSuffix(os.Getenv("WEBHOOK_DOMAIN"), "/"),
		UserDomain:               strings.TrimSuffix(os.Getenv("USER_DOMAIN"), "/"),
		LandingDomain:            strings.TrimSuffix(os.Getenv("LANDING_DOMAIN"), "/"),
		AdminDomain:              strings.TrimSuffix(os.Getenv("ADMIN_DOMAIN"), "/"),
		MiniAppURL:               miniAppURL,
		WebhookSecret:            webhookSecret,
		DatabaseURL:              os.Getenv("DATABASE_URL"),
		MigrationDatabaseURL:     os.Getenv("MIGRATION_DATABASE_URL"),
		SupportUploadDailyMB:     SupportUploadDailyLimitMB(),
		AppURLiOS:                os.Getenv("APP_URL_IOS"),
		AppURLAndroid:            os.Getenv("APP_URL_ANDROID"),
		AppURLWin:                os.Getenv("APP_URL_WIN"),
		AppURLMac:                os.Getenv("APP_URL_MAC"),
		PrivacyURL:               os.Getenv("PRIVACY_POLICY_URL"),
		TermsURL:                 os.Getenv("TERMS_OF_SERVICE_URL"),
		RulesURL:                 os.Getenv("RULES_URL"),
		LangFile:                 langFile,
		TrialDays:                getEnvInt("TRIAL_DAYS", 3),
		Socks5Proxy:              os.Getenv("SOCKS5_PROXY"),
		JWTAdminSecret:           jwtAdminSecret,
		JWTUserSecret:            jwtUserSecret,
		LogLevel:                 os.Getenv("LOG_LEVEL"),
		LogDirectory:             os.Getenv("FUSION_LOG_DIRECTORY"),
		LogReadAdminIDs:          os.Getenv("FUSION_LOG_READ_ADMIN_IDS"),
		LogEraseAdminIDs:         os.Getenv("FUSION_LOG_ERASE_ADMIN_IDS"),
		DBMaxOpenConns:           dbOpen,
		DBMaxIdleConns:           dbIdle,
		DBOperationalReserve:     dbReserve,
		WorkerConcurrency:        getEnvInt("WORKER_CONCURRENCY", 10),
		SMTPHost:                 os.Getenv("SMTP_HOST"),
		SMTPPort:                 getEnvInt("SMTP_PORT", 465),
		SMTPUser:                 os.Getenv("SMTP_USER"),
		SMTPPass:                 os.Getenv("SMTP_PASS"),
		SMTPFrom:                 os.Getenv("SMTP_FROM"),
	}
}

// LOG-01: explicit operator-controlled permission, separate from the admin role.
// A malformed allowlist denies all; browser/JWT fields cannot grant permission.
func (c *Config) FullLogAccess(id int, role string, erase bool) bool {
	if c == nil || id <= 0 || role != "admin" {
		return false
	}
	raw := c.LogReadAdminIDs
	if erase {
		raw = c.LogEraseAdminIDs
	}
	found := false
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		n, err := strconv.Atoi(part)
		if err != nil || n <= 0 || strconv.Itoa(n) != part {
			return false
		}
		if n == id {
			found = true
		}
	}
	return found
}

func SupportUploadDailyLimitMB() int { return getEnvInt("SUPPORT_UPLOAD_DAILY_MB", 200) }
