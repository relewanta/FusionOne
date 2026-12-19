package web

import (
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestRedirectExternalScriptAndManualFallback(t *testing.T) {
	h, mock := setupRedirectTestEnv(t)
	mock.ExpectQuery("SELECT key, value FROM settings").WillReturnRows(sqlmock.NewRows([]string{"key", "value"}))
	w := httptest.NewRecorder()
	h.HandleAppRedirect(w, httptest.NewRequest("GET", "/api/redirect?app=happ&url=https%3A%2F%2Fsubscription.example.test%2Fsynthetic-fixture", nil))
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `id="vpn-import"`)
	require.Contains(t, w.Body.String(), `href="happ://add/https://subscription.example.test/synthetic-fixture"`)
	require.Contains(t, w.Body.String(), `<script src="/api/redirect-script.js" defer></script>`)
	require.NotContains(t, w.Body.String(), "<script>")
	require.NotContains(t, w.Body.String(), "window.location")
	require.Equal(t, "no-store, private", w.Header().Get("Cache-Control"))
	require.Equal(t, "no-referrer", w.Header().Get("Referrer-Policy"))
	js := httptest.NewRecorder()
	h.HandleAppRedirectScript(js, httptest.NewRequest("GET", "/api/redirect-script.js", nil))
	require.Equal(t, 200, js.Code)
	require.Contains(t, js.Header().Get("Content-Type"), "application/javascript")
	require.Equal(t, "nosniff", js.Header().Get("X-Content-Type-Options"))
	require.NotContains(t, js.Body.String(), "synthetic-fixture", "static script never includes subscription URL")
	require.NoError(t, mock.ExpectationsWereMet())
	// Optional export to own container tmp only, for actual Nginx/JS contract proof.
	if dir := os.Getenv("R1_IMPORT_FIXTURE_DIR"); dir != "" {
		require.Equal(t, "/tmp/p068-fixture", dir)
		require.NoError(t, os.Mkdir(dir, 0700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "redirect.html"), w.Body.Bytes(), 0600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "redirect.js"), js.Body.Bytes(), 0600))
	}
}
