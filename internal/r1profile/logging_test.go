package r1profile

import (
	"encoding/json"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
)

func TestCanonicalLogsSQLMountedRedactedCurrentAdminAndSeparateErase(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private-logs")
	f := newCanonicalAuthFixtureConfig(t, func(c *CanonicalAuthConfig) {
		c.Config.LogDirectory = dir
		c.Config.MetricsToken = strings.Repeat("m", 40)
		closeLogs, err := ConfigureCanonicalLogs(&StartupConfig{Auth: c})
		require.NoError(t, err)
		t.Cleanup(closeLogs)
	})
	slog.Info("fixture "+f.auth.Config.MetricsToken, "otp", "654321", "initData", "private-assertion", "email", "private@example.test", "ip", "203.0.113.9", "url", "vless://private-vpn-credential")
	cookie, admin := supportStaffSecurityFixture(t, f, "admin")
	moderator, mod := supportStaffSecurityFixture(t, f, "moderator")
	f.auth.Config.LogReadAdminIDs = strconv.Itoa(admin) + "," + strconv.Itoa(mod)
	read := f.request("GET", "/api/admin/logs?class=app", "", cookie)
	require.Equal(t, 200, read.Code, read.Body.String())
	require.Contains(t, read.Body.String(), "fixture")
	for _, secret := range []string{"654321", "private-assertion", "private@example.test", "203.0.113.9", "private-vpn-credential", f.auth.Config.MetricsToken} {
		require.NotContains(t, read.Body.String(), secret)
	}
	require.Equal(t, 401, f.request("GET", "/api/admin/logs?class=app", "").Code)
	require.Equal(t, 403, f.request("GET", "/api/admin/logs?class=app", "", moderator).Code)
	stat, err := os.Stat(dir)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0700), stat.Mode().Perm())
	erase := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/admin/logs/erase", strings.NewReader(`{"class":"app","operation":"`+uuid.NewString()+`","confirm":"ERASE_CLASS"}`))
		req.Header.Set("Origin", "https://admin.example.test")
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(cookie)
		w := httptest.NewRecorder()
		f.startup.handler().ServeHTTP(w, req)
		return w
	}
	require.Equal(t, 403, erase().Code, "read permission cannot erase")
	f.auth.Config.LogEraseAdminIDs = strconv.Itoa(admin)
	w := erase()
	require.Equal(t, 200, w.Code, w.Body.String())
	audit := f.request("GET", "/api/admin/logs?class=admin_audit", "", cookie)
	require.Equal(t, 200, audit.Code)
	var records struct {
		Data []json.RawMessage `json:"data"`
	}
	require.NoError(t, json.Unmarshal(audit.Body.Bytes(), &records))
	require.NotEmpty(t, records.Data)
	_, err = f.f.DB.Exec(`UPDATE admin_users SET role='moderator' WHERE id=$1`, admin)
	require.NoError(t, err)
	require.Equal(t, 403, f.request("GET", "/api/admin/logs?class=app", "", cookie).Code, "old admin cookie cannot bypass current role")
	require.Equal(t, 403, erase().Code)
}

func TestCanonicalLogConfigurationNoImplicitSinkAndInvalidPath(t *testing.T) {
	_, err := ConfigureCanonicalLogs(nil)
	require.ErrorIs(t, err, ErrStartup)
	writer, flags, prefix := log.Writer(), log.Flags(), log.Prefix()
	closeLogs, err := ConfigureCanonicalLogs(&StartupConfig{})
	require.NoError(t, err)
	closeLogs()
	require.Equal(t, writer, log.Writer())
	require.Equal(t, flags, log.Flags())
	require.Equal(t, prefix, log.Prefix())
	// Existing logger policy tests cover age classes/permissions/ownership. This
	// test verifies startup fails visibly before opening an unsafe directory.
	path := filepath.Join(t.TempDir(), "ordinary-file")
	require.NoError(t, os.WriteFile(path, []byte("fixture"), 0600))
	c := &CanonicalAuthConfig{Config: &config.Config{LogDirectory: path}}
	_, err = ConfigureCanonicalLogs(&StartupConfig{Auth: c})
	require.ErrorIs(t, err, ErrStartup)
}
