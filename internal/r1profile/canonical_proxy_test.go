package r1profile

import (
	"encoding/base64"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCanonicalStartupProxyPolicyUsesReviewedEnvironment(t *testing.T) {
	t.Setenv("DATABASE_URL", "fixture-selector")
	t.Setenv("PORT", "8081")
	t.Setenv("R1_AUTH_REDIS_ADDR", "redis:6379")
	t.Setenv("R1_VERIFIED_CLOCK_SKEW", "0s")
	t.Setenv("MFA_ACTIVE_KEY_ID", "k1")
	t.Setenv("MFA_ENCRYPTION_KEYS", `{"k1":"`+base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))+`"}`)
	t.Setenv("BOT_TOKEN", "fixture:telegram-never-external")
	t.Setenv("TELEGRAM_EXCHANGE_TTL_SECONDS", "120")
	t.Setenv("TELEGRAM_SESSION_TTL_SECONDS", "600")
	t.Setenv("TRUSTED_PROXY_CIDRS", "10.9.0.7/32")
	t.Setenv("LOG_LEVEL", "WARN")
	t.Setenv("FUSION_LOG_DIRECTORY", "/tmp/r1-private-logs")
	t.Setenv("FUSION_LOG_READ_ADMIN_IDS", "101")
	t.Setenv("FUSION_LOG_ERASE_ADMIN_IDS", "102")
	c, err := LoadStartupConfig()
	require.NoError(t, err)
	require.Equal(t, []netip.Prefix{netip.MustParsePrefix("10.9.0.7/32")}, c.Auth.Config.TrustedProxyCIDRs)
	require.Equal(t, "WARN", c.Auth.Config.LogLevel)
	require.Equal(t, "/tmp/r1-private-logs", c.Auth.Config.LogDirectory)
	require.Equal(t, "101", c.Auth.Config.LogReadAdminIDs)
	require.Equal(t, "102", c.Auth.Config.LogEraseAdminIDs)
	for _, bad := range []string{"0.0.0.0/0", "::/0", "not-an-ip"} {
		t.Setenv("TRUSTED_PROXY_CIDRS", bad)
		_, err = LoadStartupConfig()
		require.ErrorIs(t, err, ErrStartup)
	}
}

func TestProductionStartupIgnoresTestOnlyEnvironmentSwitches(t *testing.T) {
	t.Setenv("PORT", "8081")
	t.Setenv("R1_AUTH_REDIS_ADDR", "redis:6379")
	t.Setenv("R1_VERIFIED_CLOCK_SKEW", "0s")
	t.Setenv("MFA_ACTIVE_KEY_ID", "k1")
	t.Setenv("MFA_ENCRYPTION_KEYS", `{"k1":"`+base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))+`"}`)
	t.Setenv("BOT_TOKEN", "fixture:telegram-never-external")
	t.Setenv("TELEGRAM_EXCHANGE_TTL_SECONDS", "120")
	t.Setenv("TELEGRAM_SESSION_TTL_SECONDS", "600")
	t.Setenv("R1_TEST_SUBSCRIPTION_MILLISECONDS", "owner_approved")
	t.Setenv("DATABASE_URL", "postgres://db/fusion_r1_test_rub_one")
	t.Setenv("R1_CLOSED_TEST_POLICY", `{"allowed_telegram_ids":[123],"owner_approval_ref":"owner_test_only"}`)
	c, err := LoadStartupConfig()
	require.NoError(t, err)
	require.False(t, c.TestMillisecondStart)
	require.Nil(t, c.Auth.ClosedTest)
	require.Nil(t, c.ClosedTelegram)
	t.Setenv("DATABASE_URL", "postgres://db/production")
	c, err = LoadStartupConfig()
	require.NoError(t, err)
	require.False(t, c.TestMillisecondStart)
}

func TestCanonicalProxySQLTrustedClientsSeparateAndDirectSpoofCannotEvadeLimit(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	f.cfg.Auth.Config.TrustedProxyCIDRs = []netip.Prefix{netip.MustParsePrefix("10.9.0.7/32")}
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	defer started.close()
	request := func(remote, client string) int {
		r := httptest.NewRequest("POST", "/api/auth/telegram/miniapp", strings.NewReader(`{}`))
		r.RemoteAddr = remote + ":1234"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Real-IP", client)
		r.Header.Set("X-Forwarded-For", client+", 10.9.0.7")
		w := httptest.NewRecorder()
		started.handler().ServeHTTP(w, r)
		return w.Code
	}
	for range 30 {
		require.Equal(t, 401, request("10.9.0.7", "198.51.100.41"))
	}
	require.Equal(t, 429, request("10.9.0.7", "198.51.100.41"))
	require.Equal(t, 401, request("10.9.0.7", "198.51.100.42"), "a second client must not share the proxy's exhausted IP bucket")
	for range 30 {
		require.Equal(t, 401, request("192.0.2.51", "198.51.100.52"))
	}
	require.Equal(t, 429, request("192.0.2.51", "198.51.100.53"), "untrusted direct peer cannot rotate headers to bypass its bucket")
}
