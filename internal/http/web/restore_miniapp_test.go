package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/testutil"
)

func restoreMiniAssertion(bot string, at time.Time) string {
	user := `{"id":8860123,"first_name":"Synthetic"}`
	fields := url.Values{"auth_date": {fmt.Sprint(at.Unix())}, "user": {user}}
	seed := hmac.New(sha256.New, []byte("WebAppData"))
	seed.Write([]byte(bot))
	mac := hmac.New(sha256.New, seed.Sum(nil))
	mac.Write([]byte("auth_date=" + fields.Get("auth_date") + "\nuser=" + user))
	fields.Set("hash", hex.EncodeToString(mac.Sum(nil)))
	return fields.Encode()
}
func TestRestoreMiniHTTPActualSignedExchangeResumeAndEpochFence(t *testing.T) {
	f := testutil.R1PaidDevices(t, v1candidate.InstallFresh)
	db := testutil.Postgres(t)
	repo := repository.New(db)
	addr := os.Getenv("INTEGRATION_REDIS_ADDR")
	require.NotEmpty(t, addr)
	sm := state.New(addr)
	t.Cleanup(func() { _ = sm.Client().Close() })
	require.NoError(t, sm.Client().Ping(t.Context()).Err())
	now := f.Now.UTC().Truncate(time.Second)
	clock := func() time.Time { return now }
	skew := 5 * time.Second
	completed := now.Add(-30 * time.Second)
	epoch := uuid.NewString()
	_, err := f.DB.Exec(`INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(true,$1,false,$2,1)`, epoch, completed)
	require.NoError(t, err)
	reader, err := v1candidate.NewRestoreSessionReader(f.DB, &skew)
	require.NoError(t, err)
	capture := &sessionOTPCapture{}
	otp, err := service.NewRestoreOTP(service.NewAuthService(repo, sm, capture, nil), reader, clock)
	require.NoError(t, err)
	key := "synthetic-mini-restore-session-key"
	bot := "synthetic-local-bot-key"
	legacy := &Handler{cfg: &config.Config{JWTUserSecret: key, BotToken: bot, TelegramExchangeTTLSeconds: 300, TelegramSessionTTLSeconds: 3600}, repo: repo, state: sm}
	h, err := legacy.WithR1RestoreSessions(reader, otp, clock)
	require.NoError(t, err)
	send := func(raw string, cookie *http.Cookie) *httptest.ResponseRecorder {
		b, e := json.Marshal(map[string]string{"initData": raw})
		require.NoError(t, e)
		r := httptest.NewRequest("POST", "/api/web/telegram/auth", strings.NewReader(string(b)))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.HandleTelegramMiniAppAuth(w, r)
		return w
	}
	require.Equal(t, 400, send("", nil).Code)
	w := send(restoreMiniAssertion(bot, completed.Add(skew)), nil)
	require.Equal(t, 401, w.Code)
	require.Empty(t, w.Result().Cookies())
	assertedAt := completed.Add(skew + time.Second)
	raw := restoreMiniAssertion(bot, assertedAt)
	w = send(raw, nil)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Len(t, w.Result().Cookies(), 1)
	cookie := w.Result().Cookies()[0]
	p, err := reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	claims, err := p.ValidateUser(cookie.Value, key, now)
	require.NoError(t, err)
	require.Equal(t, assertedAt.Add(time.Hour), claims.ExpiresAt.Time.UTC())
	require.Equal(t, epoch, claims.RestoreEpoch)
	require.NotEmpty(t, claims.SessionFamily)
	now = now.Add(10 * time.Minute)
	w = send(raw, cookie)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Empty(t, w.Result().Cookies(), "resume never extends family expiry")
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=true WHERE singleton`)
	require.NoError(t, err)
	require.Equal(t, 503, send(raw, cookie).Code)
	next := uuid.NewString()
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_epoch=$1,restore_completed_at=$2 WHERE singleton`, next, now)
	require.NoError(t, err)
	w = send(raw, cookie)
	require.Equal(t, 401, w.Code)
	require.Empty(t, w.Result().Cookies(), "old initData cannot mint a new epoch session")
	now = now.Add(skew + time.Second)
	fresh := restoreMiniAssertion(bot, now)
	w = send(fresh, nil)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Len(t, w.Result().Cookies(), 1)
	current := w.Result().Cookies()[0]
	p, err = reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	claims, err = p.ValidateUser(current.Value, key, now)
	require.NoError(t, err)
	require.Equal(t, next, claims.RestoreEpoch)
	require.NoError(t, repo.RevokeSession(t.Context(), current.Value, claims.ExpiresAt.Time))
	w = send(fresh, current)
	require.Equal(t, 401, w.Code)
	require.Empty(t, w.Result().Cookies())
	// This test uses signed synthetic assertions and actual SQL/Redis; no Telegram API call.
}
