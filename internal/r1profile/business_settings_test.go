package r1profile

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/repository"
)

func TestBusinessSettingsSQLIndependentRoutesAndOwnerConfiguration(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	user, _ := f.mini(t, 9473101)
	owner, _ := supportStaffSecurityFixture(t, f, "admin")
	const path = "/api/admin/settings/quotes"
	meta := f.request("GET", "/api/web/config", "")
	require.Equal(t, http.StatusOK, meta.Code, meta.Body.String())
	require.Contains(t, meta.Body.String(), `"r1_checkout":true`)
	require.Contains(t, meta.Body.String(), `"trial_ready":false`)
	require.Contains(t, meta.Body.String(), `"documents_ready":false`)
	report := f.startup.checkReadiness(t.Context())
	require.True(t, report.Ready, "%+v", report)
	require.False(t, report.Checks["business_policy"])

	for _, url := range []string{"/api/user/orders", "/api/user/devices", "/api/user/bypass", "/api/user/order-options", "/api/user/payments", "/api/user/support/state"} {
		require.Equal(t, http.StatusUnauthorized, f.request("GET", url, "").Code, url)
		w := f.request("GET", url, "", user)
		require.Equal(t, http.StatusOK, w.Code, "%s: %s", url, w.Body.String())
	}
	for _, url := range []string{"/api/admin/tariffs", "/api/admin/bypass", "/api/admin/operations", "/api/admin/payment-cases"} {
		w := f.request("GET", url, "", owner)
		require.Equal(t, http.StatusOK, w.Code, "%s: %s", url, w.Body.String())
	}
	for _, tc := range []struct{ path, body, code string }{
		{"/api/user/orders/quote", "{}", "quote_policy_unavailable"},
		{"/api/user/subscription/rotate", "{}", "subscription_feed_unavailable"},
		{"/api/user/email/send-code", `{"email":"fixture@example.test"}`, "email_delivery_unavailable"},
	} {
		w := f.request("POST", tc.path, tc.body, user)
		require.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), tc.code)
	}
	for _, tc := range []struct{ path, code string }{
		{"/payment/webhook/platega", "payment_callbacks_unavailable"},
	} {
		w := f.request("POST", tc.path, "{}", owner)
		require.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), tc.code)
	}
	legalDraft := f.request("GET", "/api/admin/legal/draft", "", owner)
	require.Equal(t, http.StatusOK, legalDraft.Code, legalDraft.Body.String(), "owner can prepare canonical legal documents without business settings")
	legalDraftUser := f.request("GET", "/api/admin/legal/draft", "", user)
	require.Equal(t, http.StatusUnauthorized, legalDraftUser.Code)

	current := f.request("GET", path, "", owner)
	require.Equal(t, http.StatusOK, current.Code, current.Body.String())
	var q map[string]any
	require.NoError(t, json.Unmarshal(current.Body.Bytes(), &q))
	require.Equal(t, "10m", q["quote_ttl"])
	body, err := json.Marshal(map[string]any{"quote_ttl": "12m", "data_policy_ref": "fixture-local-policy", "expected_revision": q["revision"]})
	require.NoError(t, err)
	require.Equal(t, http.StatusUnauthorized, f.request("PUT", path, string(body), user).Code)
	saved := f.request("PUT", path, string(body), owner)
	require.Equal(t, http.StatusOK, saved.Code, saved.Body.String())
	require.Contains(t, saved.Body.String(), `"restart_required":true`)
	require.Equal(t, http.StatusConflict, f.request("PUT", path, string(body), owner).Code)

	restarted, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, restarted.close()) })
	f.startup = restarted
	current = f.request("GET", path, "", owner)
	require.Equal(t, http.StatusOK, current.Code, current.Body.String())
	require.Contains(t, current.Body.String(), `"quote_ttl":"12m"`)
	require.Contains(t, current.Body.String(), `"restart_required":false`)
	w := f.request("GET", "/api/user/order-options", "", user)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"payments_available":false`)
	var open, writes int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM sales_policy WHERE mode='open'`).Scan(&open))
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM owner_domain_audit WHERE resource='settings' AND changed_fields ? 'r1_quote_settings'`).Scan(&writes))
	require.Zero(t, open)
	require.Equal(t, 1, writes)
}

func TestBusinessSettingsSQLDBPrecedesEnvironmentAndMissingCredentialsCloseProvider(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	repo := repository.New(f.f.DB)
	c, err := loadBusinessSettings(t.Context(), repo.Settings, checkoutEnvironment{})
	require.NoError(t, err)
	require.Nil(t, c)
	draftSettings, err := json.Marshal(businessSettings{LegalDraft: &v1candidate.LegalBundle{Seller: v1candidate.LegalSeller{Form: "self_employed"}}})
	require.NoError(t, err)
	require.NoError(t, repo.Settings.Set(t.Context(), businessSettingsKey, string(draftSettings)))
	c, err = loadBusinessSettings(t.Context(), repo.Settings, checkoutEnvironment{})
	require.NoError(t, err)
	require.Nil(t, c, "saving a legal draft alone must not enable business/sales configuration")
	require.NoError(t, repo.Settings.Set(t.Context(), businessSettingsKey, `{"checkout":{"live":true},"publication":{"minimum_minor":199}}`))
	c, err = loadBusinessSettings(t.Context(), repo.Settings, checkoutEnvironment{})
	require.NoError(t, err)
	require.Equal(t, defaultQuoteTTL, c.QuoteTTL)
	require.NotNil(t, c.Publication)
	require.Nil(t, c.Checkout)

	restarted, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, restarted.close()) })
	require.Nil(t, restarted.auth.receipts)
	require.False(t, restarted.auth.quoteConfigured)
	require.False(t, restarted.businessPolicyReady)

	require.NoError(t, repo.Settings.Set(t.Context(), businessSettingsKey, `{"checkout":{"payload_keys":{}}}`))
	_, err = loadBusinessSettings(t.Context(), repo.Settings, checkoutEnvironment{})
	require.ErrorIs(t, err, ErrStartup)
}
