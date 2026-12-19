package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/notifier"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/testutil"
)

type sessionOTPCapture struct {
	notifier.Notifier
	code string
}

func (n *sessionOTPCapture) SendOTP(_ context.Context, _ string, code string) error {
	n.code = code
	return nil
}

type rotatingOTPPort struct {
	inner *service.RestoreOTP
	after func()
}

func (p rotatingOTPPort) Send(ctx context.Context, email string) error {
	return p.inner.Send(ctx, email)
}
func (p rotatingOTPPort) Verify(ctx context.Context, email, code string) (string, error) {
	epoch, err := p.inner.Verify(ctx, email, code)
	if p.after != nil {
		p.after()
	}
	return epoch, err
}
func TestRestoreSessionsHTTPActualOTPAndSQLCookieEpochFence(t *testing.T) {
	f := testutil.R1PaidDevices(t, v1candidate.InstallFresh)
	db := testutil.Postgres(t)
	repo := repository.New(db)
	addr := os.Getenv("INTEGRATION_REDIS_ADDR")
	require.NotEmpty(t, addr, "owned Redis required; configured outage must fail")
	sm := state.New(addr)
	t.Cleanup(func() { _ = sm.Client().Close() })
	require.NoError(t, sm.Client().Ping(t.Context()).Err())
	clock := func() time.Time { return *f.Now }
	skew := time.Second
	reader, err := v1candidate.NewRestoreSessionReader(f.DB, &skew)
	require.NoError(t, err)
	epoch := uuid.NewString()
	_, err = f.DB.Exec(`INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(true,$1,false,$2,1)`, epoch, f.Now.Add(-time.Minute))
	require.NoError(t, err)
	capture := &sessionOTPCapture{}
	otp, err := service.NewRestoreOTP(service.NewAuthService(repo, sm, capture, nil), reader, clock)
	require.NoError(t, err)
	key := "synthetic-web-restore-session-key"
	legacy := &Handler{cfg: &config.Config{JWTUserSecret: key}, repo: repo, state: sm}
	h, err := legacy.WithR1RestoreSessions(reader, otp, clock)
	require.NoError(t, err)
	require.Nil(t, legacy.r1Sessions)
	wrap, err := middleware.RestoreSessionGate(reader, key, key, clock)
	require.NoError(t, err)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /send", h.HandleSendOTP)
	mux.HandleFunc("POST /verify", h.HandleVerifyOTP)
	mux.HandleFunc("GET /api/files/{id}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	handler := wrap(mux)
	send := func(path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		handler.ServeHTTP(w, r)
		return w
	}
	email := "bound-" + uuid.NewString() + "@example.test"
	w := send("/send", `{"email":"`+email+`"}`)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.NotEmpty(t, capture.code)
	w = send("/verify", `{"email":"`+email+`","code":"`+capture.code+`"}`)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Len(t, w.Result().Cookies(), 1)
	cookie := w.Result().Cookies()[0]
	p, err := reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	claims, err := p.ValidateUser(cookie.Value, key, clock())
	require.NoError(t, err)
	require.Equal(t, epoch, claims.RestoreEpoch)
	require.True(t, cookie.HttpOnly && cookie.Secure)
	require.Equal(t, http.SameSiteStrictMode, cookie.SameSite)
	w = send("/verify", `{"email":"`+email+`","code":"`+capture.code+`"}`)
	require.Equal(t, 401, w.Code)
	require.Empty(t, w.Result().Cookies())
	// Simulate a new trusted completed epoch; no actual restore/data operation.
	next := uuid.NewString()
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET restore_epoch=$1 WHERE singleton`, next)
	require.NoError(t, err)
	r := httptest.NewRequest("GET", "/api/files/fixture", nil)
	r.AddCookie(cookie)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	require.Equal(t, 401, w.Code)
	// Rotate after a real OTP verifier returns, before profile lookup/token issue.
	email2 := "changed-" + uuid.NewString() + "@example.test"
	require.NoError(t, otp.Send(t.Context(), email2))
	changed := rotatingOTPPort{inner: otp, after: func() {
		_, e := f.DB.Exec(`UPDATE security_recovery_state SET restore_epoch=$1 WHERE singleton`, uuid.NewString())
		require.NoError(t, e)
	}}
	fenced, err := legacy.WithR1RestoreSessions(reader, changed, clock)
	require.NoError(t, err)
	w = httptest.NewRecorder()
	fenced.HandleVerifyOTP(w, httptest.NewRequest("POST", "/verify", strings.NewReader(`{"email":"`+email2+`","code":"`+capture.code+`"}`)))
	require.Equal(t, 503, w.Code)
	require.Empty(t, w.Result().Cookies())
	var users int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM users WHERE email=$1`, email2).Scan(&users))
	require.Zero(t, users, "stale proof cannot initialize a profile")
	for _, entry := range []http.HandlerFunc{h.HandleGenerateTelegramLink} {
		w = httptest.NewRecorder()
		entry(w, httptest.NewRequest("POST", "/", nil))
		require.Equal(t, 503, w.Code)
	}
}
