package middleware

import (
	"database/sql"
	"errors"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
	"testing"
	"time"
)

func TestDeletedAdminCannotUseExistingCookie(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	token, err := auth.GenerateJWT("long-enough-test-secret", 7, "former", "admin")
	require.NoError(t, err)
	mock.ExpectQuery("FROM admin_users WHERE id").WithArgs(7).WillReturnError(sql.ErrNoRows)
	req := httptest.NewRequest("POST", "/api/admin/add_days", nil)
	req.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
	rec := httptest.NewRecorder()
	called := false
	AdminAuth("long-enough-test-secret", func(http.ResponseWriter, *http.Request) { called = true }, repository.New(db).AdminUser)(rec, req)
	require.False(t, called)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAdminServiceBearerRevocationBlocksRequests(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	secret := "service-revoke-test-secret"
	token, err := auth.GenerateJWT(secret, 2, "agent-service", "admin")
	require.NoError(t, err)
	claims, err := auth.ValidateJWT(token, secret)
	require.NoError(t, err)
	cfg := &config.Config{JWTAdminSecret: secret, AdminServiceToken: token, AdminServiceLogin: "agent-service", AdminServiceAllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}}
	mock.ExpectQuery("SELECT EXISTS\\(SELECT 1 FROM revoked_sessions").
		WithArgs(repository.SessionTokenDigest(token), "admin", "2", claims.SessionIssuedAt()).
		WillReturnRows(sqlmock.NewRows([]string{"revoked"}).AddRow(true))
	req := httptest.NewRequest(http.MethodGet, "/api/admin/tariffs", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	called := false
	SessionSafety(cfg, repository.New(db))(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })).ServeHTTP(rec, req)
	require.False(t, called)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAdminAuthorizationUsesCurrentDatabaseRole(t *testing.T) {
	for _, unavailable := range []bool{false, true} {
		t.Run(map[bool]string{false: "demoted admin", true: "database unavailable"}[unavailable], func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer db.Close()
			token, err := auth.GenerateJWT("role-test-secret", 7, "former", "admin")
			require.NoError(t, err)
			query := mock.ExpectQuery("FROM admin_users WHERE id").WithArgs(7)
			if unavailable {
				query.WillReturnError(errors.New("database unavailable"))
			} else {
				query.WillReturnRows(sqlmock.NewRows([]string{"id", "login", "password_hash", "role", "name", "telegram_id", "created_at"}).AddRow(7, "former", "", "moderator", "Former", 0, time.Now()))
			}
			req := httptest.NewRequest("POST", "/api/admin/add_days", nil)
			req.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
			rec := httptest.NewRecorder()
			called := false
			RequireAdmin("role-test-secret", func(http.ResponseWriter, *http.Request) { called = true }, repository.New(db).AdminUser)(rec, req)
			require.False(t, called)
			if unavailable {
				require.Equal(t, http.StatusUnauthorized, rec.Code)
			} else {
				require.Equal(t, http.StatusForbidden, rec.Code)
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
