package admin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/testutil"
)

type rotatingAdminPolicy struct {
	source *v1candidate.RestoreSessionReader
	calls  int
	rotate func()
}

func (p *rotatingAdminPolicy) ReadSessionPolicy(ctx context.Context) (auth.RestoreSessionPolicy, error) {
	p.calls++
	if p.calls == 2 {
		p.rotate()
	}
	return p.source.ReadSessionPolicy(ctx)
}
func TestRestoreAdminHTTPActualPasswordMFAEpochAndCurrentRole(t *testing.T) {
	f := testutil.R1PaidDevices(t, v1candidate.InstallFresh)
	db, repo := adminTestDB(t)
	addr := os.Getenv("INTEGRATION_REDIS_ADDR")
	require.NotEmpty(t, addr)
	sm := state.New(addr)
	t.Cleanup(func() { _ = sm.Client().Close() })
	require.NoError(t, sm.Client().Ping(t.Context()).Err())
	now := time.Now().UTC().Truncate(time.Second)
	clock := func() time.Time { return now }
	skew := time.Second
	epoch := uuid.NewString()
	_, err := f.DB.Exec(`INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(true,$1,false,$2,1)`, epoch, now.Add(-time.Minute))
	require.NoError(t, err)
	reader, err := v1candidate.NewRestoreSessionReader(f.DB, &skew)
	require.NoError(t, err)
	keys, err := auth.NewMFAKeyring("v1", map[string]string{"v1": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("m", 32)))})
	require.NoError(t, err)
	cfg := &config.Config{JWTAdminSecret: strings.Repeat("a", 40), MFAKeys: keys}
	password := "synthetic-password-for-restore"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	require.NoError(t, err)
	login := "restore-" + uuid.NewString()
	var id int
	require.NoError(t, db.QueryRow(`INSERT INTO admin_users(login,password_hash,role,name) VALUES($1,$2,'admin','Synthetic Owner') RETURNING id`, login, string(hash)).Scan(&id))
	legacy := NewHandler(cfg, repo, nil, nil, sm, nil)
	h, err := legacy.WithR1RestoreSessions(reader, clock)
	require.NoError(t, err)
	require.Nil(t, legacy.r1Sessions)
	attempt := 0
	loginAs := func(handler *Handler, pass, code string) *httptest.ResponseRecorder {
		raw, e := json.Marshal(map[string]string{"login": login, "password": pass, "code": code})
		require.NoError(t, e)
		r := httptest.NewRequest("POST", "/api/admin/login", strings.NewReader(string(raw)))
		attempt++
		r.RemoteAddr = "192.0.2." + strconv.Itoa(attempt) + ":1234"
		w := httptest.NewRecorder()
		handler.HandleWebAdminLogin(w, r)
		return w
	}
	w := loginAs(h, password, "")
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Len(t, w.Result().Cookies(), 1)
	cookie := w.Result().Cookies()[0]
	p, err := reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	claims, err := p.ValidateAdmin(cookie.Value, cfg.JWTAdminSecret, now)
	require.NoError(t, err)
	require.Equal(t, epoch, claims.RestoreEpoch)
	require.True(t, cookie.HttpOnly && cookie.Secure)
	wrap, err := middleware.RestoreSessionGate(reader, cfg.JWTAdminSecret, cfg.JWTAdminSecret, clock)
	require.NoError(t, err)
	protected := wrap(middleware.RequireAdmin(cfg.JWTAdminSecret, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }, repo.AdminUser))
	request := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/api/admin/fixture", nil)
		r.AddCookie(cookie)
		protected.ServeHTTP(w, r)
		return w
	}
	require.Equal(t, 204, request().Code)
	_, err = db.Exec(`UPDATE admin_users SET role='moderator' WHERE id=$1`, id)
	require.NoError(t, err)
	require.Equal(t, 403, request().Code, "current role overrides signed owner role")
	_, err = db.Exec(`UPDATE admin_users SET role='admin' WHERE id=$1`, id)
	require.NoError(t, err)
	next := uuid.NewString()
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET restore_epoch=$1 WHERE singleton`, next)
	require.NoError(t, err)
	require.Equal(t, 401, request().Code)
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=true WHERE singleton`)
	require.NoError(t, err)
	w = loginAs(h, password, "")
	require.Equal(t, 503, w.Code)
	require.Empty(t, w.Result().Cookies())
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false WHERE singleton`)
	require.NoError(t, err)
	require.Equal(t, 401, loginAs(h, "wrong-password", "").Code)
	secret := "JBSWY3DPEHPK3PXP"
	encrypted, err := keys.Encrypt(strconv.Itoa(id), secret)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO admin_mfa(admin_id,secret,enabled,last_counter) VALUES($1,$2,true,0)`, id, encrypted)
	require.NoError(t, err)
	w = loginAs(h, password, "")
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"mfa_required":true`)
	require.Empty(t, w.Result().Cookies())
	code, err := auth.TOTP(secret, time.Now().Unix()/30+1)
	require.NoError(t, err)
	w = loginAs(h, password, code)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Len(t, w.Result().Cookies(), 1)
	require.Equal(t, 401, loginAs(h, password, code).Code)
	// Independent fixture case: disable MFA, retain ciphertext/key, then rotate
	// policy during the password-check→issuance window.
	_, err = db.Exec(`UPDATE admin_mfa SET enabled=false WHERE admin_id=$1`, id)
	require.NoError(t, err)
	rotating := &rotatingAdminPolicy{source: reader, rotate: func() {
		_, e := f.DB.Exec(`UPDATE security_recovery_state SET restore_epoch=$1 WHERE singleton`, uuid.NewString())
		require.NoError(t, e)
	}}
	fenced, err := legacy.WithR1RestoreSessions(rotating, clock)
	require.NoError(t, err)
	w = loginAs(fenced, password, "")
	require.Equal(t, 503, w.Code)
	require.Empty(t, w.Result().Cookies())
	var retained string
	require.NoError(t, db.QueryRow(`SELECT secret FROM admin_mfa WHERE admin_id=$1`, id).Scan(&retained))
	require.Equal(t, encrypted, retained)
}
