package r1profile

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
)

type closedBrowserOTP struct {
	email string
	code  string
	epoch string
	sent  int
	used  bool
}

func (o *closedBrowserOTP) Send(_ context.Context, email string) error {
	o.email, o.code, o.used = email, "123456", false
	o.sent++
	return nil
}
func (o *closedBrowserOTP) Verify(_ context.Context, email, code string) (string, error) {
	if o.used || email != o.email || code != o.code || o.epoch == "" {
		return "", auth.ErrRestoreSession
	}
	o.used = true
	return o.epoch, nil
}

func TestClosedTestPolicyRejectsUnknownAndProtectsIDs(t *testing.T) {
	for _, raw := range []string{`null`, `{}`, `{"allowed_telegram_ids":[],"owner_approval_ref":"owner_test"}`, `{"allowed_telegram_ids":[0],"owner_approval_ref":"owner_test"}`, `{"allowed_telegram_ids":[1,1],"owner_approval_ref":"owner_test"}`, `{"allowed_telegram_ids":[1],"owner_approval_ref":"owner_test","public":true}`, `{"allowed_telegram_ids":[1],"allowed_telegram_ids":[2],"owner_approval_ref":"owner_test"}`, `{"allowed_telegram_ids":[9223372036854775808],"owner_approval_ref":"owner_test"}`, `{"allowed_telegram_ids":[1],"browser_email_bindings":[{"email":"bad","telegram_id":1}],"owner_approval_ref":"owner_test"}`, `{"allowed_telegram_ids":[1],"browser_email_bindings":[{"email":"A@example.test","telegram_id":1}],"owner_approval_ref":"owner_test"}`, `{"allowed_telegram_ids":[1],"browser_email_bindings":[{"email":"a@example.test","telegram_id":2}],"owner_approval_ref":"owner_test"}`, `{"allowed_telegram_ids":[1,2],"browser_email_bindings":[{"email":"a@example.test","telegram_id":1},{"email":"b@example.test","telegram_id":1}],"owner_approval_ref":"owner_test"}`} {
		_, err := parseClosedTestPolicy(raw)
		require.ErrorIs(t, err, ErrStartup)
	}
	p, err := parseClosedTestPolicy(`{"allowed_telegram_ids":[987654321],"owner_approval_ref":"owner_test"}`)
	require.NoError(t, err)
	require.True(t, p.allows(987654321))
	require.False(t, p.allows(1))
	require.False(t, p.allows(0))
	bound, err := parseClosedTestPolicy(`{"allowed_telegram_ids":[987654321],"browser_email_bindings":[{"email":"owner@example.test","telegram_id":987654321}],"owner_approval_ref":"owner_test"}`)
	require.NoError(t, err)
	require.True(t, bound.allows(987654321))
	id, ok := bound.browserTelegramID("owner@example.test")
	require.True(t, ok)
	require.Equal(t, int64(987654321), id)
	_, ok = bound.browserTelegramID("outsider@example.test")
	require.False(t, ok)
	require.NotContains(t, fmt.Sprintf("%v %#v", p, p), "987654321")
	require.NotContains(t, fmt.Sprintf("%v %#v", bound, bound), "owner@example.test")
	raw, err := json.Marshal(p)
	require.NoError(t, err)
	require.Equal(t, "{}", string(raw))
	var normal *ClosedTestPolicy
	require.True(t, normal.allows(1))
}

func TestClosedTestWebOTPRequiresBoundExistingAllowlistedTelegramIdentity(t *testing.T) {
	otp := &closedBrowserOTP{}
	f := newCanonicalAuthFixtureConfig(t, func(c *CanonicalAuthConfig) {
		p, err := parseClosedTestPolicy(`{"allowed_telegram_ids":[987654321,987654322],"browser_email_bindings":[{"email":"owner@example.test","telegram_id":987654321},{"email":"missing@example.test","telegram_id":987654322}],"owner_approval_ref":"owner_test_browser_otp"}`)
		require.NoError(t, err)
		c.ClosedTest = p
		c.OTP = otp
	})
	_, _ = f.mini(t, 987654321)
	var epoch string
	require.NoError(t, f.f.DB.QueryRow(`SELECT restore_epoch FROM security_recovery_state`).Scan(&epoch))
	otp.epoch = epoch
	outsider := f.request("POST", "/api/auth/send-code", `{"email":"outsider@example.test"}`)
	require.Equal(t, http.StatusForbidden, outsider.Code)
	require.Contains(t, outsider.Body.String(), "public_registration_closed")
	require.Zero(t, otp.sent)
	missing := f.request("POST", "/api/auth/send-code", `{"email":"missing@example.test"}`)
	require.Equal(t, http.StatusForbidden, missing.Code, "email binding cannot mint or select an identity without an existing Telegram account")
	require.Zero(t, otp.sent)
	sent := f.request("POST", "/api/auth/send-code", `{"email":"owner@example.test"}`)
	require.Equal(t, http.StatusOK, sent.Code)
	require.Equal(t, 1, otp.sent)
	wrong := f.request("POST", "/api/auth/verify", `{"email":"owner@example.test","code":"000000"}`)
	require.Equal(t, http.StatusUnauthorized, wrong.Code)
	verified := f.request("POST", "/api/auth/verify", `{"email":"owner@example.test","code":"123456"}`)
	require.Equal(t, http.StatusOK, verified.Code)
	require.Len(t, verified.Result().Cookies(), 1)
	cookie := verified.Result().Cookies()[0]
	require.True(t, cookie.Secure)
	require.True(t, cookie.HttpOnly)
	require.Equal(t, http.SameSiteLaxMode, cookie.SameSite)
	require.Equal(t, http.StatusOK, f.request("GET", "/api/user/me", "", cookie).Code)
	replay := f.request("POST", "/api/auth/verify", `{"email":"owner@example.test","code":"123456"}`)
	require.Equal(t, http.StatusUnauthorized, replay.Code)

	// Browser email access is not a second account-creation route: the Telegram
	// session and the user row stay bound to the same allowlisted identity.
	var users, linked int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*),count(*) FILTER(WHERE verified_email IS NOT NULL) FROM users WHERE telegram_id=987654321`).Scan(&users, &linked))
	require.Equal(t, 1, users)
	require.Zero(t, linked)

}
func TestClosedTestSQLOnlySignedAllowlistedMiniIdentityNoEmailSignup(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	p, err := parseClosedTestPolicy(`{"allowed_telegram_ids":[987654321],"owner_approval_ref":"owner_test"}`)
	require.NoError(t, err)
	f.auth.ClosedTest = p
	f.cfg.Auth = &f.auth
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, started.close()) })
	f.startup = started
	for _, path := range []string{"/api/auth/send-code", "/api/auth/verify"} {
		w := f.request(http.MethodPost, path, `{"email":"not-allowed@example.test","code":"123456"}`)
		require.Equal(t, 403, w.Code)
		require.Contains(t, w.Body.String(), "public_registration_closed")
	}
	// Signature validation must run before allowlist selection. No untrusted ID
	// or malformed assertion can create an account or gain a session.
	body := `{"initData":"user=%7B%22id%22%3A987654321%7D&hash=invalid"}`
	require.Equal(t, 401, f.request("POST", "/api/auth/telegram/miniapp", body).Code)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			raw := signedCanonicalAssertion(f.auth.Config.BotToken, 987654322, f.now)
			b, _ := json.Marshal(map[string]string{"initData": raw})
			w := f.request("POST", "/api/auth/telegram/miniapp", string(b))
			if w.Code != 403 {
				t.Errorf("foreign signed identity status=%d", w.Code)
			}
		}()
	}
	wg.Wait()
	var n int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM users WHERE telegram_id=987654322`).Scan(&n))
	require.Zero(t, n)
	cookie, _ := f.mini(t, 987654321)
	require.Equal(t, 200, f.request("GET", "/api/user/me", "", cookie).Code)
	// Removing the participant from a new closed policy revokes ingress even
	// while the signed cookie remains cryptographically valid.
	f.auth.ClosedTest, err = parseClosedTestPolicy(`{"allowed_telegram_ids":[987654323],"owner_approval_ref":"owner_test_changed"}`)
	require.NoError(t, err)
	f.cfg.Auth = &f.auth
	next, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, next.close()) })
	f.startup = next
	require.Equal(t, 401, f.request("GET", "/api/user/me", "", cookie).Code)
}
