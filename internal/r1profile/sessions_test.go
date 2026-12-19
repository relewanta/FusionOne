package r1profile

import (
	"context"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"os"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/bot"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/notifier"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/testutil"
	"strings"
	"testing"
	"time"
)

type assemblyOTP struct {
	notifier.Notifier
	code string
}

func (n *assemblyOTP) SendOTP(_ context.Context, _ string, code string) error {
	n.code = code
	return nil
}

func TestAssembledRestoreRoutesRestartHoldAndEpoch(t *testing.T) {
	f := testutil.R1PaidDevices(t, v1candidate.InstallFresh)
	repo := repository.New(testutil.Postgres(t))
	addr := os.Getenv("INTEGRATION_REDIS_ADDR")
	require.NotEmpty(t, addr)
	sm := state.New(addr)
	t.Cleanup(func() { _ = sm.Client().Close() })
	require.NoError(t, sm.Client().Ping(t.Context()).Err())
	now := time.Now().UTC().Truncate(time.Second)
	clock := func() time.Time { return now }
	epoch := uuid.NewString()
	_, err := f.DB.Exec(`INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(true,$1,false,$2,1)`, epoch, now.Add(-time.Minute))
	require.NoError(t, err)
	key := "synthetic-assembly-session-signing-key"
	cfg := &config.Config{JWTAdminSecret: key, JWTUserSecret: key}
	capture := &assemblyOTP{}
	a := service.NewAuthService(repo, sm, capture, nil)
	links := service.NewAccountLinkService(repo, sm, nil, nil)
	services := &service.Services{Auth: a, AccountLink: links}
	skew := time.Second
	c := SessionConfig{Primary: f.DB, VerifiedSkew: &skew, Now: clock, Config: cfg, Repo: repo, Auth: a, Links: links,
		Web:   web.NewHandler(cfg, repo, services, nil, nil, sm, nil, nil, nil),
		Admin: admin.NewHandler(cfg, repo, services, nil, sm, capture),
		Bot:   bot.NewHandler(cfg, repo, services, nil, sm, nil, nil)}
	runtime, err := AssembleSessions(c)
	require.NoError(t, err)
	request := func(h http.Handler, method, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://example.test"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://example.test")
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	email := uuid.NewString() + "@example.test"
	w := request(runtime.HTTP, "POST", "/api/auth/send-code", `{"email":"`+email+`"}`)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.NotEmpty(t, capture.code)
	w = request(runtime.HTTP, "POST", "/api/auth/verify", `{"email":"`+email+`","code":"`+capture.code+`"}`)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.NotEmpty(t, w.Result().Cookies())
	cookie := w.Result().Cookies()[0]
	p, err := runtime.Reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	claims, err := p.ValidateUser(cookie.Value, key, now)
	require.NoError(t, err)
	restarted, err := AssembleSessions(c)
	require.NoError(t, err)
	p, err = restarted.Reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	require.Equal(t, epoch, p.Epoch)
	for _, path := range []string{"/api/files/missing", "/api/user/me", "/api/admin/me", "/api/auth/send-code", "/unknown"} {
		_, err = f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=true WHERE singleton`)
		require.NoError(t, err)
		w = request(restarted.HTTP, "GET", path, "")
		require.Equal(t, 503, w.Code, path)
	}
	next := uuid.NewString()
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET restore_epoch=$1,recovery_hold=false WHERE singleton`, next)
	require.NoError(t, err)
	for _, path := range []string{"/api/files/missing", "/api/user/me", "/api/admin/me", "/unknown"} {
		w = request(restarted.HTTP, "GET", path, "", cookie)
		require.Equal(t, 401, w.Code, path)
	}
	// Current cookie does reach the actual direct-file handler, which denies a
	// missing private object. An old second cookie must still close that path.
	p, err = restarted.Reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	token, err := p.IssueUser(key, claims.UserID, email, now, time.Hour)
	require.NoError(t, err)
	current := &http.Cookie{Name: "user_token", Value: token}
	w = request(restarted.HTTP, "GET", "/api/files/missing", "", current)
	require.Equal(t, 404, w.Code, w.Body.String())
	oldAdmin, err := auth.GenerateJWT(key, 1, "fixture", "admin")
	require.NoError(t, err)
	w = request(restarted.HTTP, "GET", "/api/files/missing", "", current, &http.Cookie{Name: "admin_token", Value: oldAdmin})
	require.Equal(t, 401, w.Code)
	c.VerifiedSkew = nil
	_, err = AssembleSessions(c)
	require.ErrorIs(t, err, auth.ErrRestoreSession)
	// A primary read failure closes even sessionless ingress, never restored Redis.
	require.NoError(t, f.DB.Close())
	w = request(restarted.HTTP, "POST", "/api/auth/send-code", `{"email":"`+email+`"}`)
	require.Equal(t, 503, w.Code)
}
