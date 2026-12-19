package admin

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
)

func TestSettingsIncludePublicIntegrationAddressesOnly(t *testing.T) {
	h, cfg, mock := setupOwnerCatalogTestEnv(t)
	cfg.UserDomain = "https://account.example.test/"
	cfg.WebhookDomain = "https://telegram-webhook.example.test"
	cfg.MiniAppURL = "https://mini.example.test/app/"
	cfg.BotToken = "test-bot-token-do-not-expose"
	cfg.PlategaMID = "test-merchant-do-not-expose"
	cfg.PlategaSecret = "test-platega-secret-do-not-expose"
	cfg.JWTAdminSecret = "test-jwt-secret-do-not-expose"
	mock.ExpectQuery("SELECT key, value FROM settings").WillReturnRows(sqlmock.NewRows([]string{"key", "value"}))
	expectOwnerCounter(mock, "settings", 1)
	rec := httptest.NewRecorder()
	h.HandleWebAdminSettingsGet(rec, httptest.NewRequest("GET", "/api/admin/settings", nil))
	require.Equal(t, 200, rec.Code)
	var record adminSettingsRecord
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &record))
	require.Equal(t, "https://account.example.test/payment/webhook", record.IntegrationLinks.PlategaCallbackURL)
	require.Equal(t, cfg.MiniAppURL, record.IntegrationLinks.MiniAppURL)
	for _, secret := range []string{cfg.BotToken, cfg.PlategaMID, cfg.PlategaSecret, cfg.JWTAdminSecret, cfg.WebhookDomain} {
		require.NotContains(t, rec.Body.String(), secret)
	}
	require.Equal(t, fixtureOwnerRevision(settingsRecord(record.AppSettings).Revision), record.Revision, "read-only links are outside editable revision")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestIntegrationLinksFallbackAndMissingConfiguration(t *testing.T) {
	settings := repository.AppSettings{TrialDays: 3, TrialDevices: 3, LegalRevision: "1", AppName: "VPN"}
	h := &Handler{cfg: &config.Config{UserDomain: "https://account.example.test"}}
	initial := h.settingsResponse(settings)
	require.Equal(t, "https://account.example.test/app/", initial.IntegrationLinks.MiniAppURL)
	h.cfg.MiniAppURL = "https://other.example.test/custom-app/"
	require.Equal(t, initial.Revision, h.settingsResponse(settings).Revision, "runtime address changes do not create edit conflicts")
	for _, bad := range []string{"http://account.example.test", "https://user:secret@example.test", "https://account.example.test?token=secret", "https://account.example.test/#secret", "javascript:alert(1)"} {
		h.cfg = &config.Config{UserDomain: bad, MiniAppURL: bad}
		links := h.settingsResponse(settings).IntegrationLinks
		require.Empty(t, links.MiniAppURL)
		require.Empty(t, links.PlategaCallbackURL)
	}
	h.cfg = nil
	require.Empty(t, h.settingsResponse(settings).IntegrationLinks.MiniAppURL)
}
