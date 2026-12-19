package web

import (
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"net/url"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
	"testing"
)

func TestRedirectEscapesHTMLAndScript(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectQuery("SELECT key, value FROM settings").WillReturnRows(sqlmock.NewRows([]string{"key", "value"}))
	h := &Handler{cfg: &config.Config{}, repo: repository.New(db)}
	target := `https://example.test/\" onmouseover=\"alert(1)</script><script>alert(2)</script>`
	req := httptest.NewRequest("GET", "/api/redirect?app=happ&url="+url.QueryEscape(target), nil)
	rec := httptest.NewRecorder()
	h.HandleAppRedirect(rec, req)
	require.Equal(t, 200, rec.Code)
	require.NotContains(t, rec.Body.String(), "</script><script>")
	require.NotContains(t, rec.Body.String(), "<script>")
	require.Contains(t, rec.Body.String(), `<script src="/api/redirect-script.js" defer></script>`)
	require.Contains(t, rec.Body.String(), "&lt;/script&gt;")
	require.NoError(t, mock.ExpectationsWereMet())
}
func TestRedirectRejectsActiveConfiguredScheme(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectQuery("SELECT key, value FROM settings").WillReturnRows(sqlmock.NewRows([]string{"key", "value"}).AddRow("vpn_apps", `[{"id":"bad","scheme":"javascript:alert(1)"}]`))
	h := &Handler{cfg: &config.Config{}, repo: repository.New(db)}
	rec := httptest.NewRecorder()
	h.HandleAppRedirect(rec, httptest.NewRequest("GET", "/api/redirect?app=bad&url=https://example.test", nil))
	require.Equal(t, 400, rec.Code)
	require.NoError(t, mock.ExpectationsWereMet())
}
