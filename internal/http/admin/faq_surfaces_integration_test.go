package admin

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
)

func TestFAQSurfacesSaveAndToggleIndependently(t *testing.T) {
	db, repo := adminTestDB(t)
	ownerCtx := nativeOwnerContext(t, repo)
	h := NewHandler(&config.Config{}, repo, nil, nil, nil, nil)
	get := httptest.NewRecorder()
	h.HandleWebAdminSettingsGet(get, httptest.NewRequest("GET", "/api/admin/settings", nil))
	require.Equal(t, 200, get.Code, get.Body.String())
	var current adminSettingsRecord
	require.NoError(t, json.Unmarshal(get.Body.Bytes(), &current))
	current.TrialEnabled = false
	current.LandingFAQText = "<b>Что за сервис?</b>\nОтвет для лендинга."
	current.AccountFAQText = "<b>Где моя подписка?</b>\nОтвет для кабинета."
	for _, enabled := range []bool{false, true, false} {
		current.AccountFAQEnabled = enabled
		payload := struct {
			repository.AppSettings
			ExpectedRevision string `json:"expected_revision"`
		}{current.AppSettings, current.Revision}
		body, err := json.Marshal(payload)
		require.NoError(t, err)
		response := httptest.NewRecorder()
		h.HandleWebAdminSettingsSave(response, httptest.NewRequest("POST", "/api/admin/settings_save", strings.NewReader(string(body))).WithContext(ownerCtx))
		require.Equal(t, 200, response.Code, response.Body.String())
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &current))
		require.Equal(t, enabled, current.AccountFAQEnabled)
		require.Equal(t, payload.LandingFAQText, current.LandingFAQText)
		require.Equal(t, payload.AccountFAQText, current.AccountFAQText)
		loaded, err := repository.LoadSettings(t.Context(), repo.Settings, &config.Config{})
		require.NoError(t, err)
		require.Equal(t, enabled, loaded.AccountFAQEnabled)
		require.Equal(t, payload.LandingFAQText, loaded.LandingFAQText)
		require.Equal(t, payload.AccountFAQText, loaded.AccountFAQText)
	}
	var count int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM settings WHERE key='faq_text'`).Scan(&count))
	require.Zero(t, count, "the obsolete shared setting must not be recreated")
	// Limits apply independently to both collections.
	current.LandingFAQText = "<b>Вопрос?</b>Ответ"
	current.AccountFAQText = strings.Repeat("я", 50001)
	require.ErrorContains(t, validateSettings(&current.AppSettings), "личного кабинета")
	current.AccountFAQText = "<b>Вопрос?</b>Ответ"
	current.LandingFAQText = strings.Repeat("я", 50001)
	require.ErrorContains(t, validateSettings(&current.AppSettings), "лендинга")
}
