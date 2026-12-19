package web

import (
	"encoding/json"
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
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/testutil"
)

func TestRestoreEmailLinkHTTPActualOTPProofEpochConflictAndReplay(t *testing.T) {
	f := testutil.R1PaidDevices(t, v1candidate.InstallFresh)
	db := testutil.Postgres(t)
	repo := repository.New(db)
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
	skew := time.Second
	reader, err := v1candidate.NewRestoreSessionReader(f.DB, &skew)
	require.NoError(t, err)
	capture := &sessionOTPCapture{}
	otp, err := service.NewRestoreOTP(service.NewAuthService(repo, sm, capture, nil), reader, clock)
	require.NoError(t, err)
	key := "synthetic-email-link-signing-key-32"
	base := &Handler{cfg: &config.Config{JWTUserSecret: key}, repo: repo, state: sm}
	links := service.NewAccountLinkService(repo, sm, nil, nil)
	h, err := base.WithR1RestoreSessions(reader, otp, clock)
	require.NoError(t, err)
	h, err = h.WithR1AccountLinks(links)
	require.NoError(t, err)
	user, err := repo.User.EnsureUserTelegram(t.Context(), 991092001, "fixture")
	require.NoError(t, err)
	issue := func() string {
		p, e := reader.ReadSessionPolicy(t.Context())
		require.NoError(t, e)
		token, e := p.IssueUser(key, user.ID, "", now, time.Hour)
		require.NoError(t, e)
		return token
	}
	token := issue()
	send := func(handler *Handler, path, email, code, value string) *httptest.ResponseRecorder {
		body, e := json.Marshal(map[string]string{"email": email, "code": code})
		require.NoError(t, e)
		r := httptest.NewRequest("POST", path, strings.NewReader(string(body)))
		r.AddCookie(&http.Cookie{Name: "user_token", Value: value})
		w := httptest.NewRecorder()
		if path == "/send" {
			handler.HandleLinkEmailSend(w, r)
		} else {
			handler.HandleLinkEmailVerify(w, r)
		}
		return w
	}
	// Send DTO only permits email; verification DTO also carries code.
	sendCode := func(email string) {
		r := httptest.NewRequest("POST", "/send", strings.NewReader(`{"email":"`+email+`"}`))
		r.AddCookie(&http.Cookie{Name: "user_token", Value: token})
		w := httptest.NewRecorder()
		h.HandleLinkEmailSend(w, r)
		require.Equal(t, 200, w.Code, w.Body.String())
	}
	email := uuid.NewString() + "@example.test"
	sendCode(email)
	w := send(h, "/verify", email, capture.code, token)
	require.Equal(t, 200, w.Code, w.Body.String())
	loaded, err := repo.User.GetByID(t.Context(), user.ID)
	require.NoError(t, err)
	require.Equal(t, email, loaded.Email.String)
	require.Equal(t, 400, send(h, "/verify", email, capture.code, token).Code)
	secondary, err := repo.User.EnsureUserEmail(t.Context(), uuid.NewString()+"@example.test")
	require.NoError(t, err)
	rows := func() string {
		var raw string
		require.NoError(t, db.QueryRow(`SELECT jsonb_agg(to_jsonb(u) ORDER BY id)::text FROM users u WHERE id IN ($1,$2)`, user.ID, secondary.ID).Scan(&raw))
		return raw
	}
	before := rows()
	sendCode(secondary.Email.String)
	require.Equal(t, 409, send(h, "/verify", secondary.Email.String, capture.code, token).Code)
	require.JSONEq(t, before, rows())
	_, err = links.ProcessEmailLink(t.Context(), user.ID, secondary.Email.String)
	require.ErrorIs(t, err, repository.ErrIdentityConflict)
	require.JSONEq(t, before, rows())
	third := uuid.NewString() + "@example.test"
	sendCode(third)
	oldCode := capture.code
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET restore_epoch=$1 WHERE singleton`, uuid.NewString())
	require.NoError(t, err)
	require.Equal(t, 401, send(h, "/verify", third, oldCode, token).Code)
	token = issue()
	require.Equal(t, 400, send(h, "/verify", third, oldCode, token).Code)
	rotated := rotatingOTPPort{inner: otp, after: func() {
		_, e := f.DB.Exec(`UPDATE security_recovery_state SET restore_epoch=$1 WHERE singleton`, uuid.NewString())
		require.NoError(t, e)
	}}
	fenced, err := base.WithR1RestoreSessions(reader, rotated, clock)
	require.NoError(t, err)
	fenced, err = fenced.WithR1AccountLinks(links)
	require.NoError(t, err)
	fourth := uuid.NewString() + "@example.test"
	sendCode(fourth)
	require.Equal(t, 503, send(fenced, "/verify", fourth, capture.code, token).Code)
	loaded, err = repo.User.GetByID(t.Context(), user.ID)
	require.NoError(t, err)
	require.Equal(t, email, loaded.Email.String)
}
