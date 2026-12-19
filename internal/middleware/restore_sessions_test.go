package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
)

type restoreSessionSourceFixture struct {
	policy auth.RestoreSessionPolicy
	err    error
	calls  int
	after  func()
}

func (s *restoreSessionSourceFixture) ReadSessionPolicy(context.Context) (auth.RestoreSessionPolicy, error) {
	s.calls++
	if s.after != nil {
		s.after()
	}
	return s.policy, s.err
}
func TestRestoreSessionGateCoversFilesAndCurrentEpochBeforeHandler(t *testing.T) {
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
	key := "synthetic-restore-gate-signing-key"
	source := &restoreSessionSourceFixture{policy: auth.RestoreSessionPolicy{Epoch: uuid.NewString(), CompletedAt: now.Add(-time.Minute), ClockSkewKnown: true}}
	wrap, err := RestoreSessionGate(source, key, key, func() time.Time { return now })
	require.NoError(t, err)
	called := 0
	handler := wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { called++; w.WriteHeader(204) }))
	admin, err := source.policy.IssueAdmin(key, 1, "owner", "admin", now, time.Hour)
	require.NoError(t, err)
	user, err := source.policy.IssueUser(key, uuid.New(), "", now, time.Hour)
	require.NoError(t, err)
	send := func(path, name, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		if name != "" {
			r.AddCookie(&http.Cookie{Name: name, Value: token})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"/api/files/synthetic", "/api/user/me", "/api/admin/me"} {
		require.Equal(t, 204, send(path, "user_token", user).Code)
		require.Equal(t, 204, send(path, "admin_token", admin).Code)
	}
	require.Equal(t, 6, called)
	source.policy.Epoch = uuid.NewString()
	source.policy.CompletedAt = now
	for _, path := range []string{"/api/files/synthetic", "/api/user/me", "/api/admin/me"} {
		for name, token := range map[string]string{"user_token": user, "admin_token": admin} {
			w := send(path, name, token)
			require.Equal(t, 401, w.Code)
			require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
			require.Contains(t, w.Header().Get("Set-Cookie"), name+"=")
			require.NotContains(t, w.Body.String(), token)
		}
	}
	require.Equal(t, 6, called, "stale epoch never enters any downstream path")
	source.policy.Hold = true
	for _, path := range []string{"/api/admin/login", "/api/web/telegram/auth", "/api/files/synthetic", "/api/webhooks/platega"} {
		require.Equal(t, 503, send(path, "", "").Code)
	}
	require.Equal(t, 6, called)
	source.policy.Hold = false
	require.Equal(t, 204, send("/api/admin/login", "", "").Code, "available sessionless login remains possible")
	source.err = errors.New("private_sql_error")
	w := send("/api/files/synthetic", "", "")
	require.Equal(t, 503, w.Code)
	require.NotContains(t, w.Body.String(), "private_sql_error")
	require.Equal(t, 18, source.calls, "every request reads current state; no epoch cache")
}
func TestRestoreSessionGateRejectsMissingOrUncertainInputs(t *testing.T) {
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
	key := "synthetic-restore-gate-signing-key"
	source := &restoreSessionSourceFixture{}
	_, err := RestoreSessionGate(nil, key, key, time.Now)
	require.Error(t, err)
	_, err = RestoreSessionGate(source, "", key, time.Now)
	require.Error(t, err)
	_, err = RestoreSessionGate(source, key, key, nil)
	require.Error(t, err)
	wrap, err := RestoreSessionGate(source, key, key, func() time.Time { return now })
	require.NoError(t, err)
	h := wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("unavailable state reached handler") }))
	for _, p := range []auth.RestoreSessionPolicy{{}, {Epoch: uuid.NewString(), CompletedAt: now}, {Epoch: uuid.NewString(), CompletedAt: now.Add(time.Second), ClockSkewKnown: true}, {Epoch: uuid.NewString(), CompletedAt: now, ClockSkewKnown: true, AllowedClockSkew: -1}} {
		source.policy = p
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/api/files/synthetic", nil))
		require.Equal(t, 503, w.Code)
	}
}

func TestRestoreSessionGateChecksExpiryAfterPolicyRead(t *testing.T) {
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
	key := "synthetic-restore-gate-signing-key"
	source := &restoreSessionSourceFixture{policy: auth.RestoreSessionPolicy{Epoch: uuid.NewString(), CompletedAt: now.Add(-time.Minute), ClockSkewKnown: true}}
	token, err := source.policy.IssueUser(key, uuid.New(), "", now, time.Second)
	require.NoError(t, err)
	source.after = func() { now = now.Add(time.Second) }
	wrap, err := RestoreSessionGate(source, key, key, func() time.Time { return now })
	require.NoError(t, err)
	h := wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("token expired during policy read reached handler") }))
	r := httptest.NewRequest("GET", "/api/files/synthetic", nil)
	r.AddCookie(&http.Cookie{Name: "user_token", Value: token})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	require.Equal(t, 401, w.Code)
}
