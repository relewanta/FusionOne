package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
)

func TestSessionSafetyRejectsLocalPasswordOnlyCookieRemotely(t *testing.T) {
	secret := strings.Repeat("s", 40)
	token, err := auth.GenerateAdminJWT(secret, 1, "owner", "admin", true)
	require.NoError(t, err)
	called := false
	handler := SessionSafety(&config.Config{JWTAdminSecret: secret}, nil)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	req := httptest.NewRequest(http.MethodGet, "/api/admin/me", nil)
	req.RemoteAddr = "203.0.113.7:54321"
	req.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	require.Equal(t, http.StatusUnauthorized, response.Code)
	require.False(t, called)
	require.Contains(t, response.Header().Get("Set-Cookie"), "admin_token=")
}

func TestLocalAdminSessionOnlyRejectsCookieRemotely(t *testing.T) {
	secret := strings.Repeat("s", 40)
	token, err := auth.GenerateAdminJWT(secret, 1, "owner", "admin", true)
	require.NoError(t, err)
	called := false
	handler := LocalAdminSessionOnly(secret)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	req := httptest.NewRequest(http.MethodGet, "/api/admin/me", nil)
	req.RemoteAddr = "203.0.113.7:54321"
	req.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	require.Equal(t, http.StatusUnauthorized, response.Code)
	require.False(t, called)
}
