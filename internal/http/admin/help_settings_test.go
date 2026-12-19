package admin

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/repository"
)

func TestHelpSettingsSaveKeepsFaqAndGuides(t *testing.T) {
	h, _, mock := setupOwnerCatalogTestEnv(t)
	settings := repository.AppSettings{TrialDays: 3, TrialDevices: 3, LegalRevision: "1", AppName: "Калитка VPN", LandingFAQText: "Вступление\n<b>Вопрос?</b>\nМой ответ", AccountFAQText: "<b>Где моя подписка?</b>\nОткройте главную.", AccountFAQEnabled: false, VpnApps: repository.DefaultVPNApps(nil), SupportChannel: "web", StorageBackend: "local"}
	settings.GuideArticles = []repository.GuideArticle{{Slug: "happ-na-iphone", Title: "Инструкция", Body: "Текст", Published: true}}
	settings.VpnApps[0].Instructions["android"] = []string{"Установите приложение.", "Добавьте подписку из кабинета."}
	appsJSON, err := json.Marshal(settings.VpnApps)
	require.NoError(t, err)
	mock.MatchExpectationsInOrder(false)
	revision := mockSettingsStart(t, h, mock, nil)
	mock.ExpectExec("INSERT INTO settings").WithArgs("landing_faq_text", repository.FAQBody(settings.LandingFAQText)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO settings").WithArgs("account_faq_text", settings.AccountFAQText).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO settings").WithArgs("account_faq_enabled", "false").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO settings").WithArgs("vpn_apps", string(appsJSON)).WillReturnResult(sqlmock.NewResult(0, 1))
	guidesJSON, err := json.Marshal(settings.GuideArticles)
	require.NoError(t, err)
	mock.ExpectExec("INSERT INTO settings").WithArgs("guide_articles", string(guidesJSON)).WillReturnResult(sqlmock.NewResult(0, 1))
	for _, key := range []string{"terms_url", "rules_url", "privacy_url", "app_name", "support_channel", "storage_backend", "support_media_max_days", "support_media_max_size_mb", "trial_enabled", "trial_days", "trial_devices", "trial_bypass_gb", "legal_revision", "trial_tariff_id"} {
		mock.ExpectExec("INSERT INTO settings").WithArgs(key, sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
	}
	savedFixture := settings
	savedFixture.LandingFAQText = repository.FAQBody(settings.LandingFAQText)
	mockSettingsFinish(t, mock, savedFixture)
	rec := httptest.NewRecorder()
	h.HandleWebAdminSettingsSave(rec, fixtureSettingsRequest(t, settings, revision))
	require.Equal(t, 200, rec.Code, rec.Body.String())
	var saved adminSettingsRecord
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &saved))
	require.Equal(t, "<b>Вопрос?</b>\nМой ответ", saved.LandingFAQText)
	require.NotContains(t, saved.LandingFAQText, "Вступление")
	require.Equal(t, settings.AccountFAQText, saved.AccountFAQText)
	require.False(t, saved.AccountFAQEnabled)
	require.Equal(t, settings.GuideArticles, saved.GuideArticles)
	require.NotEmpty(t, saved.Revision)
	mock.ExpectQuery("SELECT key, value FROM settings").WillReturnRows(sqlmock.NewRows([]string{"key", "value"}).AddRow("landing_faq_text", settings.LandingFAQText).AddRow("account_faq_text", settings.AccountFAQText).AddRow("account_faq_enabled", "false").AddRow("vpn_apps", string(appsJSON)))
	loaded, err := repository.LoadSettings(t.Context(), h.repo.Settings, h.cfg)
	require.NoError(t, err)
	require.Equal(t, repository.FAQBody(settings.LandingFAQText), loaded.LandingFAQText)
	require.Equal(t, settings.AccountFAQText, loaded.AccountFAQText)
	require.False(t, loaded.AccountFAQEnabled)
	require.Equal(t, "Добавьте подписку из кабинета.", loaded.VpnApps[0].Instructions["android"].([]any)[1])
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestHelpStepLimitAppliesToBothRepresentations(t *testing.T) {
	for _, steps := range []any{[]string{strings.Repeat("я", 2001)}, []any{strings.Repeat("я", 2001)}} {
		settings := repository.AppSettings{TrialDays: 3, TrialDevices: 3, LegalRevision: "1", AppName: "Калитка VPN", VpnApps: repository.DefaultVPNApps(nil), SupportChannel: "web", StorageBackend: "local"}
		settings.VpnApps[0].Instructions["android"] = steps
		require.ErrorContains(t, validateSettings(&settings), "2000")
	}
}

func TestOmittedArticlesDoNotErasePublishedGuides(t *testing.T) {
	h, _, mock := setupOwnerCatalogTestEnv(t)
	existing := []repository.GuideArticle{{Slug: "saved-guide", Title: "Сохранено", Body: "Постоянный текст", Published: true}}
	raw, err := json.Marshal(existing)
	require.NoError(t, err)
	payload := repository.AppSettings{TrialDays: 3, TrialDevices: 3, LegalRevision: "1", AppName: "Новый бренд", VpnApps: repository.DefaultVPNApps(nil), SupportChannel: "web", StorageBackend: "local"}
	mock.MatchExpectationsInOrder(false)
	revision := mockSettingsStart(t, h, mock, map[string]string{"guide_articles": string(raw)})
	mock.ExpectExec("INSERT INTO settings").WithArgs("guide_articles", string(raw)).WillReturnResult(sqlmock.NewResult(0, 1))
	for _, key := range []string{"account_faq_text", "account_faq_enabled", "landing_faq_text", "terms_url", "rules_url", "privacy_url", "app_name", "vpn_apps", "support_channel", "storage_backend", "support_media_max_days", "support_media_max_size_mb", "trial_enabled", "trial_days", "trial_devices", "trial_bypass_gb", "legal_revision", "trial_tariff_id"} {
		mock.ExpectExec("INSERT INTO settings").WithArgs(key, sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
	}
	savedFixture := payload
	savedFixture.GuideArticles = existing
	mockSettingsFinish(t, mock, savedFixture)
	rec := httptest.NewRecorder()
	h.HandleWebAdminSettingsSave(rec, fixtureSettingsRequest(t, payload, revision))
	require.Equal(t, 200, rec.Code, rec.Body.String())
	var response adminSettingsRecord
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
	require.Equal(t, existing, response.GuideArticles)
	require.NoError(t, mock.ExpectationsWereMet())
}
