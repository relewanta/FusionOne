package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/testutil"
)

func TestRestoreLinkHTTPActualCurrentCookieAndEpochChallenge(t *testing.T) {
	f := testutil.R1PaidDevices(t, v1candidate.InstallFresh)
	db := testutil.Postgres(t)
	repo := repository.New(db)
	addr := os.Getenv("INTEGRATION_REDIS_ADDR")
	require.NotEmpty(t, addr)
	sm := state.New(addr)
	t.Cleanup(func() { _ = sm.Client().Close() })
	require.NoError(t, sm.Client().Ping(t.Context()).Err())
	now := time.Now().UTC().Truncate(time.Second)
	epoch := uuid.NewString()
	_, err := f.DB.Exec(`INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(true,$1,false,$2,1)`, epoch, now.Add(-time.Minute))
	require.NoError(t, err)
	skew := time.Second
	reader, err := v1candidate.NewRestoreSessionReader(f.DB, &skew)
	require.NoError(t, err)
	clock := func() time.Time { return now }
	otp, err := service.NewRestoreOTP(service.NewAuthService(repo, sm, &sessionOTPCapture{}, nil), reader, clock)
	require.NoError(t, err)
	key := "synthetic-current-link-signing-key"
	base := &Handler{cfg: &config.Config{JWTUserSecret: key}, repo: repo, state: sm, teleBot: &tele.Bot{Me: &tele.User{Username: "synthetic_test_bot"}}}
	h, err := base.WithR1RestoreSessions(reader, otp, clock)
	require.NoError(t, err)
	links := service.NewAccountLinkService(repo, sm, nil, nil)
	h, err = h.WithR1AccountLinks(links)
	require.NoError(t, err)
	user, err := repo.User.EnsureUserEmail(t.Context(), uuid.NewString()+"@example.test")
	require.NoError(t, err)
	p, err := reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	token, err := p.IssueUser(key, user.ID, "", now, time.Hour)
	require.NoError(t, err)
	serve := func(value string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/api/user/link/telegram", nil)
		r.AddCookie(&http.Cookie{Name: "user_token", Value: value})
		middleware.UserAuth(key, h.HandleGenerateTelegramLink)(w, r)
		return w
	}
	w := serve(token)
	require.Equal(t, 200, w.Code, w.Body.String())
	var body map[string]string
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	u, err := url.Parse(body["link"])
	require.NoError(t, err)
	require.Equal(t, "/synthetic_test_bot", u.Path)
	challenge := u.Query().Get("start")
	require.NotEmpty(t, challenge)
	require.Equal(t, user.ID.String(), sm.Client().Get(t.Context(), "tg_link:r1:"+epoch+":"+challenge).Val())
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET restore_epoch=$1 WHERE singleton`, uuid.NewString())
	require.NoError(t, err)
	require.Equal(t, 401, serve(token).Code, "direct handler checks epoch even without outer ingress guard")
	for _, handler := range []http.HandlerFunc{h.HandleLinkEmailSend, h.HandleLinkEmailVerify} {
		w = httptest.NewRecorder()
		handler(w, httptest.NewRequest("POST", "/", nil))
		require.Equal(t, 401, w.Code, "candidate email operation requires a current cookie")
	}
}
