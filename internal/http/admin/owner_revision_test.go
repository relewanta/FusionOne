package admin

import (
	"encoding/json"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/repository"
	"strings"
	"testing"
)

func TestOwnerRevisionRequiresExplicitPrecondition(t *testing.T) {
	for _, v := range []string{"", " ", `""`} {
		w := httptest.NewRecorder()
		require.False(t, requireOwnerRevision(w, v))
		require.Equal(t, 428, w.Code)
	}
	for _, v := range []string{"*", "W/\"revision\"", "one,two", "bad\nrevision"} {
		w := httptest.NewRecorder()
		require.False(t, requireOwnerRevision(w, v))
		require.Equal(t, 400, w.Code)
	}
	require.True(t, requireOwnerRevision(httptest.NewRecorder(), "opaque-revision"))
}
func TestOwnerAuditDiffContainsFieldNamesOnly(t *testing.T) {
	before := map[string]any{"name": "secret-before", "notification_text": "private support text"}
	after := map[string]any{"name": "secret-after", "notification_text": "other private text"}
	require.Equal(t, []string{"name", "notification_text"}, ownerChangedFields(before, after, "name", "notification_text"))
	require.Empty(t, ownerChangedFields(before, before, "name"))
}

// Catalog handlers do not use Redis/auth login state. Keep their SQL-mock unit
// fixture independent of the login integration helper's Redis DEL side effect.
func setupOwnerCatalogTestEnv(t *testing.T) (*Handler, *config.Config, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	cfg := &config.Config{}
	return &Handler{repo: repository.New(db), cfg: cfg}, cfg, mock
}

// Explicit synthetic stamp for SQL-mock fixtures; real PostgreSQL tests read
// the database-maintained stamp instead.
func fixtureOwnerRevision(digest string) string { return "v1:1:" + digest }
func expectOwnerCounter(mock sqlmock.Sqlmock, resource string, revision int64) {
	query := "SELECT owner_revision FROM " + map[string]string{"tariff": "tariffs", "gb_package": "bypass_packages", "automation": "automation_rules"}[resource]
	if resource == "settings" {
		query = "SELECT revision FROM owner_config_revisions WHERE kind='settings'$"
	}
	mock.ExpectQuery(query).WillReturnRows(sqlmock.NewRows([]string{"revision"}).AddRow(revision))
}

func expectSettingsRows(mock sqlmock.Sqlmock, values map[string]string) {
	rows := sqlmock.NewRows([]string{"key", "value"})
	for k, v := range values {
		rows.AddRow(k, v)
	}
	mock.ExpectQuery("SELECT key, value FROM settings").WillReturnRows(rows)
}
func mockSettingsStart(t *testing.T, h *Handler, mock sqlmock.Sqlmock, initial map[string]string) string {
	t.Helper()
	expectSettingsRows(mock, initial)
	st, err := repository.LoadSettings(t.Context(), h.repo.Settings, h.cfg)
	require.NoError(t, err)
	mock.ExpectBegin()
	mock.ExpectExec("SELECT pg_advisory_xact_lock").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT revision FROM owner_config_revisions.*FOR UPDATE").WillReturnRows(sqlmock.NewRows([]string{"revision"}).AddRow(1))
	expectSettingsRows(mock, initial)
	expectOwnerCounter(mock, "settings", 1)
	return fixtureOwnerRevision(settingsRecord(st).Revision)
}
func mockSettingsFinish(t *testing.T, mock sqlmock.Sqlmock, saved repository.AppSettings) {
	t.Helper()
	raw, err := json.Marshal(saved)
	require.NoError(t, err)
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &fields))
	values := map[string]string{}
	for k, v := range fields {
		var str string
		if json.Unmarshal(v, &str) == nil {
			values[k] = str
		} else {
			values[k] = string(v)
		}
	}
	expectSettingsRows(mock, values)
	expectOwnerCounter(mock, "settings", 2)
	mock.ExpectExec("WITH authorized AS").WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
}
func fixtureSettingsRequest(t *testing.T, settings repository.AppSettings, revision string) *http.Request {
	t.Helper()
	raw, err := json.Marshal(struct {
		repository.AppSettings
		ExpectedRevision string `json:"expected_revision"`
	}{settings, revision})
	require.NoError(t, err)
	r := httptest.NewRequest("POST", "/api/admin/settings_save", strings.NewReader(string(raw)))
	return r.WithContext(actor.WithContext(r.Context(), actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "7", Role: "admin"}))
}
