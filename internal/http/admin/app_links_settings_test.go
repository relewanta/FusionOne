package admin

import (
	"database/sql/driver"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/repository"
)

type appSettingsMatcher struct {
	want  bool
	saved *string
}

func (m appSettingsMatcher) Match(value driver.Value) bool {
	raw, ok := value.(string)
	if !ok {
		return false
	}
	var apps []repository.VPNApp
	if json.Unmarshal([]byte(raw), &apps) != nil || len(apps) != 3 || apps[0].EncryptedLinks != m.want || apps[1].EncryptedLinks != m.want || apps[2].EncryptedLinks {
		return false
	}
	*m.saved = raw
	return true
}

func TestAppLinkSettingPersistsBothModes(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		t.Run(map[bool]string{true: "encrypted", false: "plain"}[enabled], func(t *testing.T) {
			h, _, mock := setupOwnerCatalogTestEnv(t)
			mock.MatchExpectationsInOrder(false)
			apps := repository.DefaultVPNApps(nil)
			apps[0].EncryptedLinks = enabled
			apps[1].EncryptedLinks = enabled
			settings := repository.AppSettings{TrialDays: 3, TrialDevices: 3, LegalRevision: "1", AppName: "Калитка VPN", VpnApps: apps, SupportChannel: "web", StorageBackend: "local"}
			revision := mockSettingsStart(t, h, mock, nil)
			var saved string
			mock.ExpectExec("INSERT INTO settings").WithArgs("vpn_apps", appSettingsMatcher{want: enabled, saved: &saved}).WillReturnResult(sqlmock.NewResult(1, 1))
			for _, key := range []string{"guide_articles", "account_faq_text", "account_faq_enabled", "landing_faq_text", "terms_url", "rules_url", "privacy_url", "app_name", "support_channel", "storage_backend", "support_media_max_days", "support_media_max_size_mb", "trial_enabled", "trial_days", "trial_devices", "trial_bypass_gb", "legal_revision", "trial_tariff_id"} {
				mock.ExpectExec("INSERT INTO settings").WithArgs(key, sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(1, 1))
			}
			mockSettingsFinish(t, mock, settings)
			rec := httptest.NewRecorder()
			h.HandleWebAdminSettingsSave(rec, fixtureSettingsRequest(t, settings, revision))
			require.Equal(t, 200, rec.Code, rec.Body.String())
			var response adminSettingsRecord
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
			require.Equal(t, enabled, response.VpnApps[0].EncryptedLinks)
			require.NotEmpty(t, response.Revision)
			mock.ExpectQuery("SELECT key, value FROM settings").WillReturnRows(sqlmock.NewRows([]string{"key", "value"}).AddRow("vpn_apps", saved))
			loaded, err := repository.LoadSettings(t.Context(), h.repo.Settings, h.cfg)
			require.NoError(t, err)
			require.Equal(t, enabled, loaded.VpnApps[1].EncryptedLinks)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestAppLinkSettingRejectsUnsupportedAppBeforeSave(t *testing.T) {
	h, _, mock := setupOwnerCatalogTestEnv(t)
	apps := repository.DefaultVPNApps(nil)
	apps[2].EncryptedLinks = true
	settings := repository.AppSettings{TrialDays: 3, TrialDevices: 3, LegalRevision: "1", AppName: "Калитка VPN", VpnApps: apps, SupportChannel: "web", StorageBackend: "local"}
	body, err := json.Marshal(settings)
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	h.HandleWebAdminSettingsSave(rec, httptest.NewRequest("POST", "/api/admin/settings_save", strings.NewReader(string(body))))
	require.Equal(t, 400, rec.Code)
	require.NoError(t, mock.ExpectationsWereMet())
}
