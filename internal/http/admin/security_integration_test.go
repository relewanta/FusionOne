package admin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/state"
	"strings"
	"testing"
	"time"
)

func TestAdminMFAEnrollmentLoginAndReplayProtection(t *testing.T) {
	redisAddr := os.Getenv("INTEGRATION_REDIS_ADDR")
	if redisAddr == "" {
		t.Skip("INTEGRATION_REDIS_ADDR not set")
	}
	sm := state.New(redisAddr)
	defer sm.Client().Close()
	db, repo := adminTestDB(t)
	keys, ke := auth.NewMFAKeyring("v1", map[string]string{"v1": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("m", 32)))})
	require.NoError(t, ke)
	cfg := &config.Config{JWTAdminSecret: strings.Repeat("a", 40), MFAKeys: keys}
	hash, e := bcrypt.GenerateFromPassword([]byte("strong-password-example"), bcrypt.MinCost)
	require.NoError(t, e)
	testID := uuid.New()
	testIP := net.IP(testID[:]).String()
	loginName := "mfa-" + testID.String()
	var id int
	e = db.QueryRow(`INSERT INTO admin_users(login,password_hash,role,name) VALUES($2,$1,'admin','MFA Test') RETURNING id`, string(hash), loginName).Scan(&id)
	require.NoError(t, e)
	h := NewHandler(cfg, repo, nil, nil, sm, nil)
	token, e := auth.GenerateJWT(cfg.JWTAdminSecret, id, loginName, "admin")
	require.NoError(t, e)
	call := func(action, code string) *httptest.ResponseRecorder {
		snapshot, err := repo.StaffSecuritySnapshot(context.Background(), id)
		require.NoError(t, err)
		body, _ := json.Marshal(map[string]string{"expected_revision": snapshot.Revision, "action": action, "password": "strong-password-example", "code": code})
		req := httptest.NewRequest("POST", "/api/admin/security", strings.NewReader(string(body)))
		req.RemoteAddr = net.JoinHostPort(testIP, "1234")
		req.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
		res := httptest.NewRecorder()
		middleware.AdminAuth(cfg.JWTAdminSecret, h.HandleSecurity, repo.AdminUser)(res, req)
		return res
	}
	response := call("setup_mfa", "")
	require.Equal(t, 200, response.Code, response.Body.String())
	var setup struct {
		Secret string `json:"secret"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &setup))
	require.NotEmpty(t, setup.Secret)
	var stored string
	require.NoError(t, db.QueryRow(`SELECT secret FROM admin_mfa WHERE admin_id=$1`, id).Scan(&stored))
	require.NotContains(t, stored, setup.Secret)
	counter := time.Now().Unix() / 30
	code, e := auth.TOTP(setup.Secret, counter)
	require.NoError(t, e)
	response = call("enable_mfa", code)
	require.Equal(t, 200, response.Code, response.Body.String())
	loginWithPassword := func(password, code string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"login": loginName, "password": password, "code": code})
		req := httptest.NewRequest("POST", "/api/admin/login", strings.NewReader(string(body)))
		req.RemoteAddr = net.JoinHostPort(testIP, "1234")
		res := httptest.NewRecorder()
		h.HandleWebAdminLogin(res, req)
		return res
	}
	login := func(code string) *httptest.ResponseRecorder {
		return loginWithPassword("strong-password-example", code)
	}
	wrongPassword := loginWithPassword("wrong-password", "")
	require.Equal(t, 401, wrongPassword.Code)
	require.NotContains(t, wrongPassword.Body.String(), "mfa_required")
	require.Empty(t, wrongPassword.Result().Cookies())
	firstStep := login("")
	require.Equal(t, 200, firstStep.Code)
	require.Contains(t, firstStep.Body.String(), `"mfa_required":true`)
	require.NotContains(t, firstStep.Body.String(), `"success":true`)
	require.Empty(t, firstStep.Result().Cookies(), "password alone must never issue an administrator session")
	next, e := auth.TOTP(setup.Secret, counter+1)
	require.NoError(t, e)
	require.Equal(t, 200, login(next).Code)
	require.Equal(t, 401, login(next).Code, "accepted second factor must not be reusable")
}
func TestSessionBarrierAllowsFreshLoginWithoutSecondDelay(t *testing.T) {
	_, repo := adminTestDB(t)
	ctx := context.Background()
	before := time.Now()
	require.NoError(t, repo.RevokeAllSessions(ctx, "admin", "42"))
	after := time.Now()
	revoked, e := repo.SessionRevoked(ctx, "old", "admin", "42", before)
	require.NoError(t, e)
	require.True(t, revoked)
	revoked, e = repo.SessionRevoked(ctx, "new", "admin", "42", after)
	require.NoError(t, e)
	require.False(t, revoked)
}
