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
