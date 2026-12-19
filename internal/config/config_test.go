package config

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfig_LoadDefaults(t *testing.T) {
	// Устанавливаем минимальные переменные окружения для прохождения паники
	t.Setenv("MFA_ACTIVE_KEY_ID", "fixture-v1")
	t.Setenv("MFA_ENCRYPTION_KEYS", `{"fixture-v1":"a2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2s="}`)
	t.Setenv("ADMIN_PASSWORD", "strongpassword123")
	t.Setenv("JWT_ADMIN_SECRET", "admin_secret_at_least_32_characters")
	t.Setenv("JWT_USER_SECRET", "user_secret_at_least_32_characters")

	cfg := Load()

	assert.NotNil(t, cfg)
	assert.Equal(t, "strongpassword123", cfg.AdminPassword)
	assert.Equal(t, "admin_secret_at_least_32_characters", cfg.JWTAdminSecret)
	assert.Equal(t, "user_secret_at_least_32_characters", cfg.JWTUserSecret)
	assert.Equal(t, "8080", cfg.Port)           // Default port
	assert.Equal(t, "redis:6379", cfg.RedisURL) // Default redis

	// Очистка окружения после теста

}

func TestTrustedProxyConfiguration(t *testing.T) {
	require.Equal(t, []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("::1/128")}, trustedProxyCIDRs(""))
	require.Equal(t, []netip.Prefix{netip.MustParsePrefix("172.30.247.10/32"), netip.MustParsePrefix("::1/128")}, trustedProxyCIDRs("172.30.247.10, ::1"))
	for _, invalid := range []string{"0.0.0.0/0", "::/0", "not-a-network", "10.0.0.1/32,"} {
		require.Panics(t, func() { trustedProxyCIDRs(invalid) })
	}
	t.Setenv("MFA_ACTIVE_KEY_ID", "fixture-v1")
	t.Setenv("MFA_ENCRYPTION_KEYS", `{"fixture-v1":"a2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2s="}`)
	t.Setenv("ADMIN_PASSWORD", "strong-test-only-password")
	t.Setenv("JWT_ADMIN_SECRET", "admin_secret_at_least_32_characters")
	t.Setenv("JWT_USER_SECRET", "user_secret_at_least_32_characters")
	t.Setenv("TRUSTED_PROXY_CIDRS", "172.30.247.10/32")
	require.Equal(t, []netip.Prefix{netip.MustParsePrefix("172.30.247.10/32")}, Load().TrustedProxyCIDRs)
}

func TestParseAdminMFAOptionalLocal(t *testing.T) {
	for raw, want := range map[string]bool{"": false, "false": false, " TRUE ": true} {
		got, err := ParseAdminMFAOptionalLocal(raw)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	for _, raw := range []string{"yes", "1", "false;true"} {
		_, err := ParseAdminMFAOptionalLocal(raw)
		require.Error(t, err)
	}
}

func TestAdminServiceCIDRsArePrivate(t *testing.T) {
	prefixes, err := ParseAdminServiceCIDRs("127.0.0.1/32,10.42.0.0/24,::1/128")
	require.NoError(t, err)
	require.Len(t, prefixes, 3)
	for _, invalid := range []string{"203.0.113.8/32", "0.0.0.0/0", ""} {
		if invalid == "" {
			continue // empty uses the loopback-only default
		}
		_, err := ParseAdminServiceCIDRs(invalid)
		require.Error(t, err)
	}
}

func TestAdminServiceConfigurationRequiresCompletePrivateScope(t *testing.T) {
	for _, tc := range []struct {
		token, login, cidr string
		valid              bool
	}{
		{"", "", "", true},
		{"short", "automation", "127.0.0.1/32", false},
		{"01234567890123456789012345678901", "", "127.0.0.1/32", false},
		{"01234567890123456789012345678901", "automation", "203.0.113.8/32", false},
		{"01234567890123456789012345678901", "automation", "127.0.0.1/32", true},
	} {
		t.Setenv("MFA_ACTIVE_KEY_ID", "fixture-v1")
		t.Setenv("MFA_ENCRYPTION_KEYS", `{"fixture-v1":"a2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2s="}`)
		t.Setenv("ADMIN_PASSWORD", "strong-test-only-password")
		t.Setenv("JWT_ADMIN_SECRET", "admin_secret_at_least_32_characters")
		t.Setenv("JWT_USER_SECRET", "user_secret_at_least_32_characters")
		t.Setenv("ADMIN_SERVICE_TOKEN", tc.token)
		t.Setenv("ADMIN_SERVICE_LOGIN", tc.login)
		t.Setenv("ADMIN_SERVICE_ALLOWED_CIDRS", tc.cidr)
		if tc.valid {
			require.NotPanics(t, func() { Load() })
		} else {
			require.Panics(t, func() { Load() })
		}
	}
}

func TestConfig_LandingDomain(t *testing.T) {
	t.Setenv("MFA_ACTIVE_KEY_ID", "fixture-v1")
	t.Setenv("MFA_ENCRYPTION_KEYS", `{"fixture-v1":"a2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2s="}`)
	t.Setenv("ADMIN_PASSWORD", "strongpassword123")
	t.Setenv("JWT_ADMIN_SECRET", "admin_secret_at_least_32_characters")
	t.Setenv("JWT_USER_SECRET", "user_secret_at_least_32_characters")

	// По умолчанию лендинг на одном домене с кабинетом
	assert.Equal(t, "", Load().LandingDomain)

	t.Setenv("LANDING_DOMAIN", "https://example.com/")
	assert.Equal(t, "https://example.com", Load().LandingDomain)
}

func TestConfigRequiresSeparateJWTSecrets(t *testing.T) {
	t.Setenv("MFA_ACTIVE_KEY_ID", "fixture-v1")
	t.Setenv("MFA_ENCRYPTION_KEYS", `{"fixture-v1":"a2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2s="}`)
	t.Setenv("ADMIN_PASSWORD", "test-only-strong-password")
	t.Setenv("JWT_SECRET", "old-shared-secret-that-is-no-longer-supported")
	t.Setenv("JWT_ADMIN_SECRET", "")
	t.Setenv("JWT_USER_SECRET", "")
	require.Panics(t, func() { Load() })
}
