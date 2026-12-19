package admin

import (
	"context"
	"database/sql"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
)

func setupAdminAuthTestEnv(t *testing.T) (*Handler, *config.Config, sqlmock.Sqlmock) {
	if os.Getenv("INTEGRATION_REDIS_ADDR") == "" {
		t.Skip("INTEGRATION_REDIS_ADDR not set; requires owned integration fixture")
	}
	db, mock, err := sqlmock.New()
	require.NoError(t, err)

	cfg := &config.Config{
		JWTAdminSecret: "jwt_admin_test_secret_key_12345",
	}

	repo := repository.New(db)
	addr := os.Getenv("INTEGRATION_REDIS_ADDR")
	if addr == "" {
		addr = "localhost:6379"
	}
	sm := state.New(addr)
	keys := []string{"ratelimit:ip:admin_login:127.0.0.1", "ratelimit:ip:admin_account:admin", "ratelimit:ip:admin_account:non_existent"}
	require.NoError(t, sm.Client().Del(context.Background(), keys...).Err())
	t.Cleanup(func() { sm.Client().Del(context.Background(), keys...); sm.Client().Close() })

	h := NewHandler(cfg, repo, nil, nil, sm, nil)

	return h, cfg, mock
}

func TestServiceBearerLogoutRevokesOnlyThatToken(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	secret := "jwt_admin_test_secret_key_12345"
	token, err := auth.GenerateJWT(secret, 2, "agent-service", "admin")
	require.NoError(t, err)
	claims, err := auth.ValidateJWT(token, secret)
	require.NoError(t, err)
	cfg := &config.Config{JWTAdminSecret: secret, AdminServiceToken: token, AdminServiceLogin: "agent-service", AdminServiceAllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}}
	h := &Handler{cfg: cfg, repo: repository.New(db)}
	mock.ExpectQuery(regexp.QuoteMeta("SELECT id, login, password_hash, role, name, telegram_id, created_at FROM admin_users WHERE id = $1")).
		WithArgs(2).
		WillReturnRows(sqlmock.NewRows([]string{"id", "login", "password_hash", "role", "name", "telegram_id", "created_at"}).AddRow(2, "agent-service", "!token-only", "admin", "Automation", 0, time.Now()))
	mock.ExpectBegin()
	mock.ExpectExec("SELECT pg_advisory_xact_lock").WithArgs(repository.SessionTokenDigest(token)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO revoked_sessions").WithArgs(repository.SessionTokenDigest(token), claims.ExpiresAt.Time).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	req := httptest.NewRequest(http.MethodPost, "/api/admin/logout", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.HandleWebAdminLogout(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"revoked":true`)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestHandleWebAdminLogin(t *testing.T) {
	h, _, mock := setupAdminAuthTestEnv(t)

	t.Run("Ошибка при неверном логине", func(t *testing.T) {
		mock.ExpectQuery(regexp.QuoteMeta("SELECT id, login, password_hash, role, name, telegram_id, created_at FROM admin_users WHERE login = $1")).
			WithArgs("non_existent").
			WillReturnError(sqlmock.ErrCancelled)

		body := `{"login":"non_existent","password":"some_password"}`
		req := httptest.NewRequest("POST", "/api/admin/login", strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:9999"
		rec := httptest.NewRecorder()

		h.HandleWebAdminLogin(rec, req)

		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		assert.Contains(t, rec.Body.String(), "Неверный логин или пароль")
	})

	t.Run("Ошибка при неверном пароле", func(t *testing.T) {
		pwdHash, _ := bcrypt.GenerateFromPassword([]byte("correct_password"), bcrypt.DefaultCost)

		mock.ExpectQuery(regexp.QuoteMeta("SELECT id, login, password_hash, role, name, telegram_id, created_at FROM admin_users WHERE login = $1")).
			WithArgs("admin").
			WillReturnRows(sqlmock.NewRows([]string{"id", "login", "password_hash", "role", "name", "telegram_id", "created_at"}).
				AddRow(1, "admin", string(pwdHash), "admin", "Главный Администратор", 0, time.Now()))

		body := `{"login":"admin","password":"wrong_password"}`
		req := httptest.NewRequest("POST", "/api/admin/login", strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:9998"
		rec := httptest.NewRecorder()

		h.HandleWebAdminLogin(rec, req)

		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		assert.Contains(t, rec.Body.String(), "Неверный логин или пароль")
	})

	t.Run("Успешный вход администратора и проверка HttpOnly Cookie", func(t *testing.T) {
		h.cfg.AdminMFAOptionalLocal = true
		pwdHash, _ := bcrypt.GenerateFromPassword([]byte("admin_super_secret"), bcrypt.DefaultCost)

		mock.ExpectQuery(regexp.QuoteMeta("SELECT id, login, password_hash, role, name, telegram_id, created_at FROM admin_users WHERE login = $1")).
			WithArgs("admin").
			WillReturnRows(sqlmock.NewRows([]string{"id", "login", "password_hash", "role", "name", "telegram_id", "created_at"}).
				AddRow(1, "admin", string(pwdHash), "admin", "Главный Администратор", 0, time.Now()))

		body := `{"login":"admin","password":"admin_super_secret"}`
		req := httptest.NewRequest("POST", "/api/admin/login", strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:9997"
		rec := httptest.NewRecorder()

		mock.ExpectQuery("SELECT secret,enabled FROM admin_mfa").WithArgs(1).WillReturnError(sql.ErrNoRows)
		h.HandleWebAdminLogin(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), `"success":true`)
		assert.Contains(t, rec.Body.String(), `"role":"admin"`)
		assert.Contains(t, rec.Body.String(), `"name":"Главный Администратор"`)
		assert.NotContains(t, rec.Body.String(), `"token":`) // Токена больше нет в теле ответа

		// Проверка куки
		cookies := rec.Result().Cookies()
		require.Len(t, cookies, 1)
		assert.Equal(t, "admin_token", cookies[0].Name)
		assert.True(t, cookies[0].HttpOnly)
		assert.True(t, cookies[0].Secure)
		claims, err := auth.ValidateJWT(cookies[0].Value, h.cfg.JWTAdminSecret)
		require.NoError(t, err)
		assert.True(t, claims.LocalPasswordOnly)

		assert.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestRemoteOwnerWithoutMFAIsDeniedWhenLocalExceptionDisabled(t *testing.T) {
	h, _, mock := setupAdminAuthTestEnv(t)
	pwdHash, err := bcrypt.GenerateFromPassword([]byte("correct-local-password"), bcrypt.MinCost)
	require.NoError(t, err)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT id, login, password_hash, role, name, telegram_id, created_at FROM admin_users WHERE login = $1")).
		WithArgs("owner-without-mfa").WillReturnRows(sqlmock.NewRows([]string{"id", "login", "password_hash", "role", "name", "telegram_id", "created_at"}).
		AddRow(9, "owner-without-mfa", string(pwdHash), "admin", "Owner", 0, time.Now()))
	mock.ExpectQuery("SELECT secret,enabled FROM admin_mfa").WithArgs(9).WillReturnError(sql.ErrNoRows)
	req := httptest.NewRequest(http.MethodPost, "/api/admin/login", strings.NewReader(`{"login":"owner-without-mfa","password":"correct-local-password"}`))
	req.RemoteAddr = "203.0.113.44:1234"
	response := httptest.NewRecorder()
	h.HandleWebAdminLogin(response, req)
	require.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
	require.Empty(t, response.Result().Cookies())
	require.NotContains(t, response.Body.String(), `"success":true`)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestLocalOnlyOwnerLoginWithMFAEnabled(t *testing.T) {
	h, cfg, mock := setupAdminAuthTestEnv(t)
	cfg.AdminMFAOptionalLocal = true
	keys, err := auth.NewMFAKeyring("v1", map[string]string{"v1": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("m", 32)))})
	require.NoError(t, err)
	cfg.MFAKeys = keys
	h.security = service.NewAdminSecurityService(h.repo, h.repo.AdminUser, keys)
	password := "local-owner-password"
	pwdHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	require.NoError(t, err)
	ownerRow := func(login string) *sqlmock.Rows {
		return sqlmock.NewRows([]string{"id", "login", "password_hash", "role", "name", "telegram_id", "created_at"}).AddRow(7, login, string(pwdHash), "admin", "Owner", 0, time.Now())
	}
	loginBody := `{"login":"local-owner","password":"local-owner-password"}`
	mock.ExpectQuery(regexp.QuoteMeta("SELECT id, login, password_hash, role, name, telegram_id, created_at FROM admin_users WHERE login = $1")).WithArgs("local-owner").WillReturnRows(ownerRow("local-owner"))
	local := httptest.NewRequest("POST", "/api/admin/login", strings.NewReader(loginBody))
	local.RemoteAddr = "127.0.0.1:1234"
	localResponse := httptest.NewRecorder()
	h.HandleWebAdminLogin(localResponse, local)
	require.Equal(t, http.StatusOK, localResponse.Code, localResponse.Body.String())
	require.Len(t, localResponse.Result().Cookies(), 1)
	claims, err := auth.ValidateJWT(localResponse.Result().Cookies()[0].Value, cfg.JWTAdminSecret)
	require.NoError(t, err)
	require.True(t, claims.LocalPasswordOnly)

	remoteBody := `{"login":"remote-owner","password":"local-owner-password"}`
	mock.ExpectQuery(regexp.QuoteMeta("SELECT id, login, password_hash, role, name, telegram_id, created_at FROM admin_users WHERE login = $1")).WithArgs("remote-owner").WillReturnRows(ownerRow("remote-owner"))
	encrypted, err := keys.Encrypt("7", "JBSWY3DPEHPK3PXP")
	require.NoError(t, err)
	mock.ExpectQuery("SELECT secret,enabled FROM admin_mfa").WithArgs(7).WillReturnRows(sqlmock.NewRows([]string{"secret", "enabled"}).AddRow(encrypted, true))
	mock.ExpectQuery("SELECT secret,enabled FROM admin_mfa").WithArgs(7).WillReturnRows(sqlmock.NewRows([]string{"secret", "enabled"}).AddRow(encrypted, true))
	remote := httptest.NewRequest("POST", "/api/admin/login", strings.NewReader(remoteBody))
	remote.RemoteAddr = "203.0.113.8:1234"
	remoteResponse := httptest.NewRecorder()
	h.HandleWebAdminLogin(remoteResponse, remote)
	require.Equal(t, http.StatusOK, remoteResponse.Code, remoteResponse.Body.String())
	require.Contains(t, remoteResponse.Body.String(), `"mfa_required":true`)
	require.Empty(t, remoteResponse.Result().Cookies())
	require.NoError(t, mock.ExpectationsWereMet())
}
