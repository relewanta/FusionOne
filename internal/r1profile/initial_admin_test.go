package r1profile

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/db/v1candidate"
)

func TestInitialAdminSetupAllowlist(t *testing.T) {
	for _, path := range []string{"/api/admin/operations", "/api/admin/tariffs", "/api/admin/security/extra", "/api/auth/send-code", "/api/user/orders"} {
		require.False(t, initialAdminPath("GET", path))
		require.False(t, initialAdminPath("POST", path))
	}
	require.True(t, initialAdminPath("POST", "/api/admin/login"))
	require.True(t, initialAdminPath("POST", "/api/admin/security"))
}

func TestInitialAdminSetupSQLLoginMFAAndClosedSalesUnderHold(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	name := "initial_admin_" + uuid.NewString()[:8]
	_, err := f.f.DB.Exec(`CREATE DATABASE ` + name)
	require.NoError(t, err)
	adminURL, err := url.Parse(migrationFixtureDSN(t, f.cfg))
	require.NoError(t, err)
	adminURL.Path = "/" + name
	db, err := sql.Open("postgres", adminURL.String())
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, db.Close())
		_, err := f.f.DB.Exec(`DROP DATABASE ` + name)
		require.NoError(t, err)
	})
	require.NoError(t, v1candidate.InstallFresh(t.Context(), db))
	sales, err := v1candidate.NewSalesStore(db, time.Now, nil)
	require.NoError(t, err)
	_, err = sales.BeginRestore(t.Context())
	require.NoError(t, err)
	runtimeURL, err := url.Parse(f.cfg.DatabaseURL)
	require.NoError(t, err)
	role := runtimeURL.User.Username()
	require.Regexp(t, `^p208_[a-f0-9]+$`, role)
	_, err = db.Exec(`GRANT USAGE ON SCHEMA public TO ` + role + `; GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES IN SCHEMA public TO ` + role + `; GRANT USAGE,SELECT ON ALL SEQUENCES IN SCHEMA public TO ` + role)
	require.NoError(t, err)
	password := "fixture-first-owner-password"
	require.NoError(t, BootstrapCanonicalOwner(t.Context(), adminURL.String(), "owner", password))
	runtimeURL.Path = "/" + name
	cfg := f.cfg
	ac := *cfg.Auth
	ac.Now = func() time.Time { return f.now }
	cfg.Auth = &ac
	cfg.DatabaseURL = runtimeURL.String()
	started, err := NewStartup(t.Context(), cfg)
	require.NoError(t, err)
	defer started.close()
	f.startup = started
	var before string
	require.NoError(t, db.QueryRow(`SELECT row_to_json(s)::text FROM security_recovery_state s`).Scan(&before))
	request := func(method, path string, v any, cookie ...*http.Cookie) *structResponse {
		raw, _ := json.Marshal(v)
		w := f.request(method, path, string(raw), cookie...)
		return &structResponse{w.Code, w.Body.Bytes(), w.Result().Cookies()}
	}
	login := map[string]string{"login": "owner", "password": password}
	w := request("POST", "/api/admin/login", login)
	require.Equal(t, 200, w.code, string(w.body))
	require.Len(t, w.cookies, 1)
	cookie := w.cookies[0]
	me := request("GET", "/api/admin/me", nil, cookie)
	require.Equal(t, 200, me.code)
	require.Contains(t, string(me.body), `"initial_setup":true`)
	rootReader, err := v1candidate.NewRestoreSessionReader(db, cfg.Auth.VerifiedSkew)
	require.NoError(t, err)
	rootPolicy, err := rootReader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	normalPolicy := rootPolicy
	normalPolicy.Hold = false
	normalPolicy.CompletedAt = f.now.Add(-time.Minute)
	_, err = normalPolicy.ValidateAdmin(cookie.Value, f.auth.Config.JWTAdminSecret, f.now)
	require.Error(t, err, "setup epoch is never a normal admin session")
	for _, path := range []string{"/api/user/orders", "/api/admin/operations", "/api/admin/tariffs", "/api/auth/send-code"} {
		require.Equal(t, 503, request("POST", path, map[string]any{}, cookie).code)
	}
	require.Equal(t, 503, readinessRequest(started).Code)
	snap := request("GET", "/api/admin/security", nil, cookie)
	require.Equal(t, 200, snap.code, string(snap.body))
	var state map[string]any
	require.NoError(t, json.Unmarshal(snap.body, &state))
	setup := request("POST", "/api/admin/security", map[string]any{"action": "setup_mfa", "password": password, "expected_revision": state["revision"]}, cookie)
	require.Equal(t, 200, setup.code, string(setup.body))
	var enrollment map[string]any
	require.NoError(t, json.Unmarshal(setup.body, &enrollment))
	secret := enrollment["secret"].(string)
	code, err := auth.TOTP(secret, f.now.Unix()/30)
	require.NoError(t, err)
	enabled := request("POST", "/api/admin/security", map[string]any{"action": "enable_mfa", "password": password, "code": code, "expected_revision": enrollment["revision"]}, cookie)
	require.Equal(t, 200, enabled.code, string(enabled.body))
	require.Equal(t, 401, request("GET", "/api/admin/me", nil, cookie).code, "MFA enable invalidates the prior setup session")
	f.now = f.now.Add(31 * time.Second)
	code, err = auth.TOTP(secret, f.now.Unix()/30)
	require.NoError(t, err)
	login["code"] = code
	w = request("POST", "/api/admin/login", login)
	require.Equal(t, 200, w.code, string(w.body))
	require.Len(t, w.cookies, 1)
	require.Equal(t, 200, request("GET", "/api/admin/me", nil, w.cookies[0]).code)
	var after string
	require.NoError(t, db.QueryRow(`SELECT row_to_json(s)::text FROM security_recovery_state s`).Scan(&after))
	require.Equal(t, before, after)
	var open int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM sales_policy WHERE mode<>'recovery_hold'`).Scan(&open))
	require.Zero(t, open)
	// A subsequent recovery epoch/revision is not first-install setup authority.
	_, err = db.Exec(`UPDATE security_recovery_state SET revision=revision+1`)
	require.NoError(t, err)
	require.Equal(t, 503, request("POST", "/api/admin/login", login).code)
}

type structResponse struct {
	code    int
	body    []byte
	cookies []*http.Cookie
}
