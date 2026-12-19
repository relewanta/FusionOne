package r1profile

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/repository"
)

func TestCanonicalAdminSettingsReadAndSaveUseR1SettingsAndRevision(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	cookie, _ := supportStaffSecurityFixture(t, f, "admin")

	get := f.request("GET", "/api/admin/settings", "", cookie)
	require.Equal(t, 200, get.Code, get.Body.String())
	var settings struct {
		repository.AppSettings
		Revision string `json:"revision"`
	}
	require.NoError(t, json.Unmarshal(get.Body.Bytes(), &settings))
	require.NotEmpty(t, settings.Revision)
	settings.AppName = "Kalitka R1"
	body, err := json.Marshal(struct {
		repository.AppSettings
		ExpectedRevision string `json:"expected_revision"`
	}{settings.AppSettings, settings.Revision})
	require.NoError(t, err)
	saved := f.request("POST", "/api/admin/settings_save", string(body), cookie)
	require.Equal(t, 200, saved.Code, saved.Body.String())
	require.Contains(t, saved.Body.String(), `"app_name":"Kalitka R1"`)
	var stored string
	require.NoError(t, f.f.DB.QueryRow(`SELECT value FROM settings WHERE key='app_name'`).Scan(&stored))
	require.Equal(t, "Kalitka R1", stored)

	stale := f.request("POST", "/api/admin/settings_save", string(body), cookie)
	require.Equal(t, 409, stale.Code, stale.Body.String())
}

func TestCanonicalGeneralSettingsRejectTrialSwitchWithoutPersistingLegacyDraft(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	cookie, _ := supportStaffSecurityFixture(t, f, "admin")

	get := f.request("GET", "/api/admin/settings", "", cookie)
	require.Equal(t, 200, get.Code, get.Body.String())
	var settings struct {
		repository.AppSettings
		Revision string `json:"revision"`
	}
	require.NoError(t, json.Unmarshal(get.Body.Bytes(), &settings))
	settings.TrialEnabled = !settings.TrialEnabled
	settings.TrialDays = 3
	body, err := json.Marshal(struct {
		repository.AppSettings
		ExpectedRevision string `json:"expected_revision"`
	}{settings.AppSettings, settings.Revision})
	require.NoError(t, err)

	saved := f.request("POST", "/api/admin/settings_save", string(body), cookie)
	require.Equal(t, 409, saved.Code, saved.Body.String())
	require.Contains(t, saved.Body.String(), "trial_and_legal_settings_use_their_r1_publication_controls")
	var persisted int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM settings WHERE key='trial_enabled'`).Scan(&persisted))
	require.Zero(t, persisted, "the generic presentation endpoint must not persist the independent trial switch")
}

func TestCanonicalTrialSwitchFailsClosedWhenConfigurationIsMissing(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	cookie, _ := supportStaffSecurityFixture(t, f, "admin")

	response := f.request("GET", "/api/admin/trial-switch", "", cookie)
	require.Equal(t, 409, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), "trial_configuration_unavailable")
	var rows int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM benefit_configuration`).Scan(&rows))
	require.Zero(t, rows, "reading the switch must not invent or enable trial configuration")
}
