package web

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
)

func TestPublicHelpUsesSavedSettingsWithoutPrivateKeys(t *testing.T) {
	database, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer database.Close()
	apps := repository.DefaultVPNApps(nil)
	apps[0].Instructions["android"] = []string{"Новый шаг из редактора"}
	encoded, err := json.Marshal(apps)
	require.NoError(t, err)
	faq := "<b>Новый вопрос?</b>\nСохранённый ответ"
	mock.ExpectQuery("SELECT key, value FROM settings").WillReturnRows(sqlmock.NewRows([]string{"key", "value"}).AddRow("landing_faq_text", faq).AddRow("account_faq_text", "<b>В кабинете?</b>\nДругой ответ").AddRow("account_faq_enabled", "false").AddRow("vpn_apps", string(encoded)).AddRow("app_name", "Калитка VPN").AddRow("private_token", "not-for-public"))
	mock.ExpectQuery("SELECT .* FROM tariffs WHERE is_active").WillReturnRows(sqlmock.NewRows([]string{"id", "name", "description", "price", "duration_days", "included_devices", "extra_device_price", "is_active", "sort_order"}))
	h := NewHandler(&config.Config{}, repository.New(database), nil, nil, nil, nil, nil, nil, nil)
	rec := httptest.NewRecorder()
	h.HandleWebConfig(rec, httptest.NewRequest("GET", "/api/web/config", nil))
	require.Equal(t, 200, rec.Code)
	var data map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &data))
	var actual string
	require.NoError(t, json.Unmarshal(data["landing_faq_text"], &actual))
	require.Equal(t, faq, actual)
	require.NotContains(t, string(data["account_faq_text"]), "Сохранённый ответ")
	var accountText string
	require.NoError(t, json.Unmarshal(data["account_faq_text"], &accountText))
	require.Equal(t, "<b>В кабинете?</b>\nДругой ответ", accountText)
	require.JSONEq(t, "false", string(data["account_faq_enabled"]))
	require.JSONEq(t, "false", string(data["purchase_available"]), "unbound R1 checkout fails closed")
	require.NotContains(t, data, "faq_text")
	require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	var actualApps []repository.VPNApp
	require.NoError(t, json.Unmarshal(data["vpn_apps"], &actualApps))
	require.Equal(t, "Новый шаг из редактора", actualApps[0].Instructions["android"].([]any)[0])
	require.NotContains(t, rec.Body.String(), "not-for-public")
	require.NoError(t, mock.ExpectationsWereMet())
}
