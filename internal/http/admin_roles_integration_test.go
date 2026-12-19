package http

import (
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"os"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/container"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"strings"
	"testing"
	"time"
)

func TestAdminRouterRejectsElevatedRoutesForCurrentModerator(t *testing.T) {
	redisAddr := os.Getenv("INTEGRATION_REDIS_ADDR")
	if redisAddr == "" {
		t.Skip("INTEGRATION_REDIS_ADDR not set")
	}
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	sm := state.New(redisAddr)
	defer sm.Client().Close()
	cfg := &config.Config{JWTAdminSecret: "router-test-only-secret", JWTUserSecret: "user-test-only-secret", AdminDomain: "https://admin.example.test", UserDomain: "https://account.example.test"}
	app := &container.Container{Config: cfg, DB: db, Repo: repository.New(db), State: sm, Services: &service.Services{}}
	server := NewServer(app, nil, nil)
	// The cookie still claims admin, but the database role has been revoked.
	token, err := auth.GenerateJWT(cfg.JWTAdminSecret, 7, "former-admin", "admin")
	require.NoError(t, err)
	cases := []struct{ method, path string }{{"GET", "/api/admin/stats"}, {"GET", "/api/admin/team"}, {"POST", "/api/admin/team"}, {"DELETE", "/api/admin/team?id=8"}, {"GET", "/api/admin/audit"}, {"GET", "/api/admin/mailings"}, {"POST", "/api/admin/mailing"}, {"POST", "/api/admin/add_days"}, {"POST", "/api/admin/set_devices"}, {"POST", "/api/admin/settings_save"}, {"POST", "/api/admin/logo"}, {"GET", "/api/admin/tariffs"}, {"POST", "/api/admin/tariffs"}, {"PUT", "/api/admin/tariffs/10000000-0000-4000-8000-000000000001"}, {"GET", "/api/admin/promocodes"}, {"POST", "/api/admin/promocodes"}, {"PUT", "/api/admin/promocodes"}, {"DELETE", "/api/admin/promocodes?code=TEST"}, {"POST", "/api/admin/automations"}, {"PUT", "/api/admin/automations/1"}, {"DELETE", "/api/admin/automations/1"}, {"POST", "/api/admin/bypass"}, {"PUT", "/api/admin/bypass/packages/10000000-0000-4000-8000-000000000001"}, {"POST", "/api/admin/support/templates"}, {"DELETE", "/api/admin/support/templates?id=1"}}
	for _, row := range cases {
		t.Run(row.method+row.path, func(t *testing.T) {
			mock.ExpectQuery("SELECT EXISTS.*revoked_sessions").WithArgs(sqlmock.AnyArg(), "admin", "7", sqlmock.AnyArg()).WillReturnRows(sqlmock.NewRows([]string{"revoked"}).AddRow(false))
			mock.ExpectQuery("FROM admin_users WHERE id").WithArgs(7).WillReturnRows(sqlmock.NewRows([]string{"id", "login", "password_hash", "role", "name", "telegram_id", "created_at"}).AddRow(7, "operator", "hash", "moderator", "Operator", 0, time.Now()))
			req := httptest.NewRequest(row.method, "https://admin.example.test"+row.path, strings.NewReader(`{}`))
			req.Header.Set("Origin", "https://admin.example.test")
			req.Header.Set("Content-Type", "application/json")
			req.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
			rec := httptest.NewRecorder()
			server.httpServer.Handler.ServeHTTP(rec, req)
			require.Equal(t, 403, rec.Code, rec.Body.String())
			require.Contains(t, rec.Header().Get("Cache-Control"), "no-store")
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
