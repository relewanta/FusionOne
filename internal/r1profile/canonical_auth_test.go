package r1profile

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/testutil"
)

type canonicalAuthFixture struct {
	f       testutil.R1DeviceFixture
	startup *Startup
	cfg     StartupConfig
	auth    CanonicalAuthConfig
	now     time.Time
	host    string
	advance func(time.Duration)
}

func newCanonicalAuthFixture(t *testing.T, devices ...int64) *canonicalAuthFixture {
	return newCanonicalAuthFixtureConfig(t, nil, devices...)
}

func newCanonicalAuthFixtureConfig(t *testing.T, configure func(*CanonicalAuthConfig), devices ...int64) *canonicalAuthFixture {
	t.Helper()
	addr := os.Getenv("INTEGRATION_REDIS_ADDR")
	if addr == "" {
		t.Skip("requires owned isolated Redis")
	}
	require.Equal(t, "redis:6379", addr)
	f, c := canonicalStartupFixture(t, devices...)
	sm := state.New(addr)
	t.Cleanup(func() { require.NoError(t, sm.Client().Close()) })
	require.NoError(t, sm.Client().Ping(t.Context()).Err())
	now := time.Date(2028, 2, 29, 12, 0, 0, 0, time.UTC)
	_, err := f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=$1`, now.Add(-time.Minute))
	require.NoError(t, err)
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
	keys, err := auth.NewMFAKeyring("k1", map[string]string{"k1": key})
	require.NoError(t, err)
	skew := time.Duration(0)
	ac := CanonicalAuthConfig{Config: &config.Config{JWTAdminSecret: strings.Repeat("a", 40), JWTUserSecret: strings.Repeat("u", 40), MFAKeys: keys, BotToken: "fixture:telegram-never-external", TelegramExchangeTTLSeconds: 120, TelegramSessionTTLSeconds: 600, AdminDomain: "https://admin.example.test", UserDomain: "https://my.example.test"}, State: sm, VerifiedSkew: &skew, Now: func() time.Time { return now }}
	if configure != nil {
		configure(&ac)
	}
	c.Auth = &ac
	startup, err := NewStartup(t.Context(), c)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, startup.close()) })
	fixture := &canonicalAuthFixture{f: f, startup: startup, cfg: c, auth: ac, now: now, host: "192.0.2." + strconv.Itoa(int(now.UnixNano()%200+20))}
	fixture.advance = func(d time.Duration) { now = now.Add(d); fixture.now = now }
	return fixture
}

func TestCanonicalMiniSQLTTLReloadAndFullRevoke(t *testing.T) {
	t.Run("short_exchange_reload_and_invalid_assertions", func(t *testing.T) {
		f := newCanonicalAuthFixture(t)
		cookie, body := f.mini(t, 12345)
		now := f.now
		fresh := signedCanonicalAssertion(f.auth.Config.BotToken, 12345, now.Add(-time.Second))
		for _, raw := range []string{
			signedCanonicalAssertion(f.auth.Config.BotToken, 12345, now.Add(-23*time.Hour)),
			signedCanonicalAssertion(f.auth.Config.BotToken, 12345, now.Add(time.Second)),
			signedCanonicalAssertion("wrong-bot", 12345, now.Add(-time.Second)),
			fresh + "&auth_date=" + strconv.FormatInt(now.Unix(), 10),
		} {
			bad, err := json.Marshal(map[string]string{"initData": raw})
			require.NoError(t, err)
			w := f.request("POST", "/api/auth/telegram/miniapp", string(bad))
			require.Equal(t, 401, w.Code)
			require.Empty(t, w.Result().Cookies())
		}
		f.advance(119 * time.Second) // assertion is exactly 120s old
		require.Equal(t, 401, f.request("POST", "/api/auth/telegram/miniapp", body).Code)
		reload := f.request("POST", "/api/auth/telegram/miniapp", body, cookie)
		require.Equal(t, 200, reload.Code)
		require.Empty(t, reload.Result().Cookies(), "valid existing family reload never extends its TTL")
		f.advance(480 * time.Second) // exactly the original 600s session end
		require.Equal(t, 401, f.request("POST", "/api/auth/telegram/miniapp", body, cookie).Code)
	})
	t.Run("fresh_relaunch_with_existing_cookie", func(t *testing.T) {
		f := newCanonicalAuthFixture(t)
		cookie, previous := f.mini(t, 12345)
		f.advance(5 * time.Second)
		exchange := func(id int64, at time.Time) string {
			body, err := json.Marshal(map[string]string{"initData": signedCanonicalAssertion(f.auth.Config.BotToken, id, at)})
			require.NoError(t, err)
			return string(body)
		}
		for _, body := range []string{
			exchange(54321, f.now.Add(-time.Second)),
			exchange(12345, f.now.Add(-10*time.Second)),
			exchange(12345, f.now.Add(-5*time.Minute)),
		} {
			denied := f.request("POST", "/api/auth/telegram/miniapp", body, cookie)
			require.Equal(t, 401, denied.Code)
			require.Empty(t, denied.Result().Cookies())
		}
		fresh := exchange(12345, f.now.Add(-time.Second))
		relaunch := f.request("POST", "/api/auth/telegram/miniapp", fresh, cookie)
		require.Equal(t, 200, relaunch.Code)
		renewed := relaunch.Result().Cookies()
		require.Len(t, renewed, 1)
		require.NotEqual(t, cookie.Value, renewed[0].Value)
		require.Equal(t, 599, renewed[0].MaxAge)
		require.Equal(t, 200, f.request("GET", "/api/user/me", "", renewed[0]).Code)
		reload := f.request("POST", "/api/auth/telegram/miniapp", fresh, renewed[0])
		require.Equal(t, 200, reload.Code)
		require.Empty(t, reload.Result().Cookies())
		require.Equal(t, 401, f.request("POST", "/api/auth/telegram/miniapp", previous, renewed[0]).Code)
	})
	t.Run("full_revoke_blocks_cookie_and_fresh_family_replay", func(t *testing.T) {
		f := newCanonicalAuthFixture(t)
		cookie, body := f.mini(t, 23456)
		var owner string
		require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=23456`).Scan(&owner))
		require.NoError(t, f.startup.auth.security.RevokeAllSessionsAt(t.Context(), "user", owner, f.now))
		require.Equal(t, 401, f.request("GET", "/api/user/me", "", cookie).Code)
		for _, cookies := range [][]*http.Cookie{nil, {cookie}} {
			w := f.request("POST", "/api/auth/telegram/miniapp", body, cookies...)
			require.Equal(t, 401, w.Code, "same still-fresh signed family cannot be reissued after revoke")
			require.Empty(t, w.Result().Cookies())
		}
	})
}

// This is deliberately separate from the browser's logout route: the server
// writes a tombstone for exactly one synthetic session, and the old cookie
// must remain denied after a process restart without affecting another user.
func TestCanonicalServerRevokesExactSessionAndRejectsReplayAfterRestart(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	revokedCookie, replayBody := f.mini(t, 34567)
	otherCookie, _ := f.mini(t, 34568)
	request := func(handler http.Handler, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "my.example.test"
		req.RemoteAddr = "fixture-203.0.113.77:1234"
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	handler := f.startup.handler()
	require.Equal(t, http.StatusOK, request(handler, http.MethodGet, "/api/user/me", "", revokedCookie).Code)
	require.Equal(t, http.StatusOK, request(handler, http.MethodGet, "/api/user/me", "", otherCookie).Code)

	// Simulate the trusted server-side revocation command, not the user's
	// POST /api/auth/logout; the repository stores only a token digest.
	require.NoError(t, f.startup.auth.security.RevokeSession(t.Context(), revokedCookie.Value, f.now.Add(time.Hour)))
	var tombstones int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM revoked_sessions WHERE token_hash=$1`, repository.SessionTokenDigest(revokedCookie.Value)).Scan(&tombstones))
	require.Equal(t, 1, tombstones)
	require.Equal(t, http.StatusUnauthorized, request(handler, http.MethodGet, "/api/user/me", "", revokedCookie).Code)
	replay := request(handler, http.MethodPost, "/api/auth/telegram/miniapp", replayBody, revokedCookie)
	require.Equal(t, http.StatusUnauthorized, replay.Code)
	require.Empty(t, replay.Result().Cookies())
	require.Equal(t, http.StatusOK, request(handler, http.MethodGet, "/api/user/me", "", otherCookie).Code, "revoking one session must not affect another user")

	require.NoError(t, f.startup.close())
	restarted, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, restarted.close()) })
	f.startup = restarted
	require.Equal(t, http.StatusUnauthorized, request(restarted.handler(), http.MethodGet, "/api/user/me", "", revokedCookie).Code)
	replay = request(restarted.handler(), http.MethodPost, "/api/auth/telegram/miniapp", replayBody, revokedCookie)
	require.Equal(t, http.StatusUnauthorized, replay.Code)
	require.Empty(t, replay.Result().Cookies())
	require.Equal(t, http.StatusOK, request(restarted.handler(), http.MethodGet, "/api/user/me", "", otherCookie).Code)
}

func (f *canonicalAuthFixture) request(method, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "my.example.test"
	req.RemoteAddr = "fixture-" + uuid.NewString() + ":1234"
	req.Header.Set("Content-Type", "application/json")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	f.startup.handler().ServeHTTP(w, req)
	return w
}
func signedCanonicalAssertion(token string, id int64, at time.Time) string {
	user, _ := json.Marshal(map[string]any{"id": id, "first_name": "Fixture"})
	v := url.Values{"auth_date": {strconv.FormatInt(at.Unix(), 10)}, "user": {string(user)}, "query_id": {"fixture"}}
	keys := make([]string, 0, len(v))
	for k := range v {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := []string{}
	for _, k := range keys {
		lines = append(lines, k+"="+v.Get(k))
	}
	h := hmac.New(sha256.New, []byte("WebAppData"))
	h.Write([]byte(token))
	mac := hmac.New(sha256.New, h.Sum(nil))
	mac.Write([]byte(strings.Join(lines, "\n")))
	v.Set("hash", hex.EncodeToString(mac.Sum(nil)))
	return v.Encode()
}
func (f *canonicalAuthFixture) mini(t *testing.T, id int64) (*http.Cookie, string) {
	t.Helper()
	raw := signedCanonicalAssertion(f.auth.Config.BotToken, id, f.now.Add(-time.Second))
	body, _ := json.Marshal(map[string]string{"initData": raw})
	w := f.request("POST", "/api/auth/telegram/miniapp", string(body))
	require.Equal(t, 200, w.Code, w.Body.String())
	cookies := w.Result().Cookies()
	require.Len(t, cookies, 1)
	require.True(t, cookies[0].Secure)
	require.True(t, cookies[0].HttpOnly)
	require.Equal(t, http.SameSiteNoneMode, cookies[0].SameSite)
	return cookies[0], string(body)
}
func TestCanonicalAuthSQLMiniProfileRestartBanEpochAndClosedConsumers(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	cookie, body := f.mini(t, 12345)
	w := f.request("GET", "/api/user/me", "", cookie)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"has_telegram":true`)
	require.Contains(t, w.Body.String(), `"has_active_vpn":false`)
	reload := f.request("POST", "/api/auth/telegram/miniapp", body, cookie)
	require.Equal(t, 200, reload.Code)
	require.Empty(t, reload.Result().Cookies(), "reload must not mint/extend family")
	restarted, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	defer restarted.close()
	req := httptest.NewRequest("GET", "/api/user/me", nil)
	req.AddCookie(cookie)
	again := httptest.NewRecorder()
	restarted.handler().ServeHTTP(again, req)
	require.Equal(t, 200, again.Code, again.Body.String())
	require.Equal(t, 503, f.request("GET", "/readyz", "").Code)
	require.Equal(t, 503, f.request("POST", "/api/user/orders/quote", "{}", cookie).Code)
	var uid string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=12345`).Scan(&uid))
	_, err = f.f.DB.Exec(`UPDATE users SET access_state='banned',disabled_reason='fixture' WHERE id=$1`, uid)
	require.NoError(t, err)
	require.Equal(t, 401, f.request("GET", "/api/user/me", "", cookie).Code)
	require.Equal(t, 401, f.request("POST", "/api/auth/telegram/miniapp", body).Code)
	var state string
	require.NoError(t, f.f.DB.QueryRow(`SELECT access_state FROM users WHERE id=$1`, uid).Scan(&state))
	require.Equal(t, "banned", state)
	_, err = f.f.DB.Exec(`UPDATE users SET access_state='enabled',disabled_reason=NULL WHERE id=$1;`, uid)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`UPDATE security_recovery_state SET restore_epoch=$1`, uuid.NewString())
	require.NoError(t, err)
	require.Equal(t, 401, f.request("GET", "/api/user/me", "", cookie).Code)
	var legacy bool
	require.NoError(t, f.f.DB.QueryRow(`SELECT to_regclass('schema_migrations') IS NOT NULL OR EXISTS(SELECT 1 FROM information_schema.columns WHERE table_name='users' AND column_name='expire_at')`).Scan(&legacy))
	require.False(t, legacy)
}
func TestCanonicalAuthSQLConcurrentIdentityAndMissingJournalLogoutHold(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	raw := signedCanonicalAssertion(f.auth.Config.BotToken, 23456, f.now.Add(-time.Second))
	body, _ := json.Marshal(map[string]string{"initData": raw})
	var wg sync.WaitGroup
	responses := make(chan *httptest.ResponseRecorder, 4)
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); responses <- f.request("POST", "/api/auth/telegram/miniapp", string(body)) }()
	}
	wg.Wait()
	close(responses)
	var cookie *http.Cookie
	for w := range responses {
		require.Equal(t, 200, w.Code, w.Body.String())
		if cookie == nil {
			cookie = w.Result().Cookies()[0]
		} else {
			require.Equal(t, cookie.Value, w.Result().Cookies()[0].Value)
		}
	}
	var count int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM users WHERE telegram_id=23456`).Scan(&count))
	require.Equal(t, 1, count)
	require.Equal(t, 503, f.request("POST", "/api/auth/logout", "{}", cookie).Code, "missing independent protection cannot ACK logout")
	var revoked, held bool
	require.NoError(t, f.f.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM revoked_sessions),recovery_hold FROM security_recovery_state`).Scan(&revoked, &held))
	require.True(t, revoked)
	require.True(t, held)
	require.Equal(t, 503, f.request("GET", "/api/user/me", "", cookie).Code)
}
func TestCanonicalAuthSQLAdminLoginCurrentRoleCSRFAndMFA(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	password := "fixture-only-password"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	require.NoError(t, err)
	login := "owner-" + uuid.NewString()
	var id int
	require.NoError(t, f.f.DB.QueryRow(`INSERT INTO admin_users(login,password_hash,role) VALUES($1,$2,'admin') RETURNING id`, login, string(hash)).Scan(&id))
	body, _ := json.Marshal(map[string]string{"login": login, "password": password})
	w := f.request("POST", "/api/admin/login", string(body))
	require.Equal(t, 200, w.Code, w.Body.String())
	cookie := w.Result().Cookies()[0]
	require.Equal(t, 200, f.request("GET", "/api/admin/me", "", cookie).Code)
	_, err = f.f.DB.Exec(`UPDATE admin_users SET role='moderator' WHERE id=$1`, id)
	require.NoError(t, err)
	me := f.request("GET", "/api/admin/me", "", cookie)
	require.Equal(t, 200, me.Code)
	require.Contains(t, me.Body.String(), `"role":"moderator"`)
	require.Equal(t, 403, f.request("GET", "/api/admin/tariffs", "", cookie).Code)
	req := httptest.NewRequest("POST", "/api/admin/login", strings.NewReader(string(body)))
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Content-Type", "application/json")
	bad := httptest.NewRecorder()
	f.startup.handler().ServeHTTP(bad, req)
	require.Equal(t, 403, bad.Code)
	secret := "JBSWY3DPEHPK3PXP"
	encrypted, err := f.auth.Config.MFAKeys.Encrypt(strconv.Itoa(id), secret)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`INSERT INTO admin_mfa(admin_id,secret,enabled,last_counter) VALUES($1,$2,true,0)`, id, encrypted)
	require.NoError(t, err)
	missing := f.request("POST", "/api/admin/login", string(body))
	require.Equal(t, 200, missing.Code)
	require.Contains(t, missing.Body.String(), `"mfa_required":true`)
	require.Empty(t, missing.Result().Cookies())
	code, err := auth.TOTP(secret, f.now.Unix()/30)
	require.NoError(t, err)
	mfaBody, _ := json.Marshal(map[string]string{"login": login, "password": password, "code": code})
	valid := f.request("POST", "/api/admin/login", string(mfaBody))
	require.Equal(t, 200, valid.Code, valid.Body.String())
	require.Len(t, valid.Result().Cookies(), 1)
	replay := f.request("POST", "/api/admin/login", string(mfaBody))
	require.NotEqual(t, 200, replay.Code)
	require.Empty(t, replay.Result().Cookies())

	// The configured development exception bypasses an enrolled factor only
	// from loopback, and the resulting cookie remains unusable remotely.
	f.auth.Config.AdminMFAOptionalLocal = true
	localLoginReq := httptest.NewRequest("POST", "/api/admin/login", strings.NewReader(string(body)))
	localLoginReq.RemoteAddr = "127.0.0.1:1234"
	localLoginReq.Host = "admin.example.test"
	localLoginReq.Header.Set("Content-Type", "application/json")
	localLogin := httptest.NewRecorder()
	f.startup.handler().ServeHTTP(localLogin, localLoginReq)
	require.Equal(t, http.StatusOK, localLogin.Code, localLogin.Body.String())
	require.Contains(t, localLogin.Body.String(), `"mfa_required":true`, "R1 requires the enrolled factor even for local requests")
	require.Empty(t, localLogin.Result().Cookies())
	_, err = f.f.DB.Exec(`UPDATE admin_users SET role='disabled' WHERE id=$1`, id)
	require.NoError(t, err)
	require.Equal(t, 401, f.request("GET", "/api/admin/me", "", cookie).Code)
}

func TestCanonicalServiceBearerUsesEpochAndRevocationFence(t *testing.T) {
	f := newCanonicalAuthFixtureConfig(t, func(c *CanonicalAuthConfig) { c.SnapshotRestore = true })
	login := "agent-" + uuid.NewString()
	var id int
	require.NoError(t, f.f.DB.QueryRow(`INSERT INTO admin_users(login,password_hash,role,name) VALUES($1,'!service-token-only','admin','API service') RETURNING id`, login).Scan(&id))
	policy, err := f.startup.auth.reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	token, err := policy.IssueAdmin(f.auth.Config.JWTAdminSecret, id, login, "admin", f.now, time.Hour)
	require.NoError(t, err)
	f.auth.Config.AdminServiceToken = token
	f.auth.Config.AdminServiceLogin = login
	f.auth.Config.AdminServiceAllowedCIDRs = []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}

	request := func(method, path string, remote string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader("{}"))
		req.RemoteAddr = remote
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		f.startup.handler().ServeHTTP(w, req)
		return w
	}
	require.Equal(t, http.StatusUnauthorized, request(http.MethodGet, "/api/admin/me", "203.0.113.8:1234").Code)
	me := request(http.MethodGet, "/api/admin/me", "127.0.0.1:1234")
	require.Equal(t, http.StatusOK, me.Code, me.Body.String())
	require.Contains(t, me.Body.String(), `"role":"admin"`)
	require.Contains(t, me.Body.String(), `"login":"`+login+`"`)

	passwordLogin, err := json.Marshal(map[string]string{"login": login, "password": "not-a-password"})
	require.NoError(t, err)
	loginRequest := httptest.NewRequest(http.MethodPost, "/api/admin/login", strings.NewReader(string(passwordLogin)))
	loginRequest.RemoteAddr = "127.0.0.1:1234"
	loginRequest.Header.Set("Content-Type", "application/json")
	loginResponse := httptest.NewRecorder()
	f.startup.handler().ServeHTTP(loginResponse, loginRequest)
	require.Equal(t, http.StatusUnauthorized, loginResponse.Code)
	require.Empty(t, loginResponse.Result().Cookies())

	logout := request(http.MethodPost, "/api/admin/logout", "127.0.0.1:1234")
	require.Equal(t, http.StatusOK, logout.Code, logout.Body.String())
	require.Equal(t, http.StatusUnauthorized, request(http.MethodGet, "/api/admin/me", "127.0.0.1:1234").Code)
}
