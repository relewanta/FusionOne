package r1profile

import (
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/state"
)

func readinessRequest(s *Startup) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, httptest.NewRequest("GET", "/readyz", nil))
	return w
}

func TestReadinessUnboundAndMethodAreClosed(t *testing.T) {
	s := &Startup{}
	w := readinessRequest(s)
	require.Equal(t, 503, w.Code)
	var out readinessReport
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	require.False(t, out.Ready)
	require.False(t, out.ProductionReady)
	require.Equal(t, "canonical_ingress", out.Scope)
	for _, ok := range out.Checks {
		require.False(t, ok)
	}
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
}

func TestReadinessReportsConfiguredTelegramWebhookRegistration(t *testing.T) {
	s := &Startup{telegramWebhook: &telegramWebhook{}}
	report := s.checkReadiness(t.Context())
	require.False(t, report.Ready)
	require.False(t, report.Checks["telegram_webhook"])
	s.telegramWebhook.registered.Store(true)
	report = s.checkReadiness(t.Context())
	require.True(t, report.Checks["telegram_webhook"])
}

func TestCanonicalAuthEnvironmentUsesExistingExplicitBindings(t *testing.T) {
	for _, key := range []string{"R1_BUSINESS_POLICY", "R1_CLOSED_TEST_POLICY", "R1_TEST_TELEGRAM_WEBHOOK_SECRET", "R1_BOT_WEBHOOK_SECRET", "BOT_USERNAME", "SMTP_HOST", "TRUSTED_PROXY_CIDRS", "ADMIN_SERVICE_TOKEN", "ADMIN_SERVICE_LOGIN", "ADMIN_SERVICE_ALLOWED_CIDRS"} {
		t.Setenv(key, "")
	}
	values := map[string]string{"DATABASE_URL": "not-dialed", "PORT": "8081", "REDIS_URL": "redis:6379", "R1_AUTH_REDIS_ADDR": "redis:6379", "R1_VERIFIED_CLOCK_SKEW": "1s", "MFA_ACTIVE_KEY_ID": "k1", "MFA_ENCRYPTION_KEYS": `{"k1":"` + base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32))) + `"}`, "BOT_TOKEN": "123456:fixture-never-external", "TELEGRAM_EXCHANGE_TTL_SECONDS": "120", "TELEGRAM_SESSION_TTL_SECONDS": "600", "JWT_ADMIN_SECRET": strings.Repeat("a", 40), "JWT_USER_SECRET": strings.Repeat("u", 40), "USER_DOMAIN": "https://my.example.test", "ADMIN_DOMAIN": "https://admin.example.test", "MINI_APP_URL": "https://my.example.test/app/"}
	for k, v := range values {
		t.Setenv(k, v)
	}
	c, err := LoadStartupConfig()
	require.NoError(t, err)
	require.NotNil(t, c.Auth)
	require.NotNil(t, c.Telegram, "BOT_TOKEN binds outbound Telegram notifications without starting polling")
	require.Nil(t, c.TelegramWebhook, "incoming bot transport is opt-in")
	require.Equal(t, "redis:6379", c.AuthRedisAddr)
	require.Equal(t, "redis:6379", c.Auth.Config.RedisURL, "canonical admin consumers share the configured Redis dependency")
	require.True(t, c.Auth.SnapshotRestore)
	require.Equal(t, 600, c.Auth.Config.TelegramSessionTTLSeconds)
	t.Setenv("BOT_USERNAME", "fusion_fixture_bot")
	t.Setenv("R1_BOT_WEBHOOK_SECRET", "a-private-secret-which-is-long-enough-123")
	c, err = LoadStartupConfig()
	require.NoError(t, err)
	require.NotNil(t, c.TelegramWebhook)
	require.Equal(t, "https://my.example.test/tg/webhook", c.TelegramWebhook.PublicURL)
	require.Equal(t, "fusion_fixture_bot", c.Telegram.Me.Username)
	t.Setenv("ADMIN_SERVICE_TOKEN", strings.Repeat("s", 40))
	t.Setenv("ADMIN_SERVICE_LOGIN", "automation")
	t.Setenv("ADMIN_SERVICE_ALLOWED_CIDRS", "127.0.0.1/32")
	c, err = LoadStartupConfig()
	require.NoError(t, err)
	require.Equal(t, strings.Repeat("s", 40), c.Auth.Config.AdminServiceToken)
	require.Equal(t, "automation", c.Auth.Config.AdminServiceLogin)
	require.Equal(t, []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}, c.Auth.Config.AdminServiceAllowedCIDRs)
	for _, tc := range []struct{ token, login, cidr string }{
		{strings.Repeat("s", 31), "automation", "127.0.0.1/32"},
		{strings.Repeat("s", 40), "", "127.0.0.1/32"},
		{strings.Repeat("s", 40), "automation", "0.0.0.0/0"},
	} {
		t.Setenv("ADMIN_SERVICE_TOKEN", tc.token)
		t.Setenv("ADMIN_SERVICE_LOGIN", tc.login)
		t.Setenv("ADMIN_SERVICE_ALLOWED_CIDRS", tc.cidr)
		_, err = LoadStartupConfig()
		require.ErrorIs(t, err, ErrStartup)
	}
	for _, key := range []string{"R1_VERIFIED_CLOCK_SKEW", "MFA_ENCRYPTION_KEYS", "TELEGRAM_EXCHANGE_TTL_SECONDS", "TELEGRAM_SESSION_TTL_SECONDS"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "")
			_, err := LoadStartupConfig()
			require.ErrorIs(t, err, ErrStartup)
		})
	}
}

func TestReadinessSQLAuthOwnerHoldSchemaAndDependencyFailures(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	// Use a separate client so failure injection never stops the shared lab Redis.
	sm := state.New("redis:6379")
	closed := false
	t.Cleanup(func() {
		if !closed {
			require.NoError(t, sm.Client().Close())
		}
	})
	ac := *f.cfg.Auth
	ac.State = sm
	cfg := f.cfg
	cfg.Auth = &ac
	started, err := NewStartup(t.Context(), cfg)
	require.NoError(t, err)
	defer started.close()
	require.Equal(t, 503, readinessRequest(started).Code, "first owner is mandatory")
	dsn := migrationFixtureDSN(t, cfg)
	require.NoError(t, BootstrapCanonicalOwner(t.Context(), dsn, "owner", "fixture-owner-password"))
	require.NoError(t, BootstrapCanonicalOwner(t.Context(), dsn, "owner", "fixture-owner-password"))
	before := func() string {
		var raw string
		require.NoError(t, f.f.DB.QueryRow(`SELECT row_to_json(s)::text FROM security_recovery_state s`).Scan(&raw))
		return raw
	}()
	w := readinessRequest(started)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"production_ready":false`)
	var wg sync.WaitGroup
	codes := make(chan int, 4)
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); codes <- readinessRequest(started).Code }()
	}
	wg.Wait()
	close(codes)
	for code := range codes {
		require.Equal(t, 200, code)
	}
	var after string
	require.NoError(t, f.f.DB.QueryRow(`SELECT row_to_json(s)::text FROM security_recovery_state s`).Scan(&after))
	require.Equal(t, before, after)
	_, err = f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=true`)
	require.NoError(t, err)
	w = readinessRequest(started)
	require.Equal(t, 503, w.Code)
	require.Contains(t, w.Body.String(), `"recovery":false`)
	require.NoError(t, sm.Client().Close())
	closed = true
	w = readinessRequest(started)
	require.Equal(t, 503, w.Code)
	require.Contains(t, w.Body.String(), `"redis":false`)
	_, err = f.f.DB.Exec(`CREATE TABLE readiness_drift(id integer)`)
	require.NoError(t, err)
	w = readinessRequest(started)
	require.Equal(t, 503, w.Code)
	require.Contains(t, w.Body.String(), `"schema":false`)
	require.NoError(t, started.db.Close())
	w = readinessRequest(started)
	require.Equal(t, 503, w.Code)
	require.Contains(t, w.Body.String(), `"database":false`)
	live := httptest.NewRecorder()
	started.handler().ServeHTTP(live, httptest.NewRequest("GET", "/livez", nil))
	require.Equal(t, 200, live.Code)
}
