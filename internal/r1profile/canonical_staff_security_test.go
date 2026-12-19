package r1profile

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/service"
)

var staffFixtureIDs atomic.Int64

func staffSecurityFixture(t *testing.T, f *canonicalAuthFixture, role string) (*http.Cookie, int) {
	t.Helper()
	password := "fixture-staff-password"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	require.NoError(t, err)
	login := "staff-" + uuid.NewString()
	var id int
	require.NoError(t, f.f.DB.QueryRow(`INSERT INTO admin_users(id,login,password_hash,role) VALUES($1,$2,$3,$4) RETURNING id`, 100000000+staffFixtureIDs.Add(1), login, string(hash), role).Scan(&id))
	body, _ := json.Marshal(map[string]string{"login": login, "password": password})
	w := f.request("POST", "/api/admin/login", string(body))
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Len(t, w.Result().Cookies(), 1)
	return w.Result().Cookies()[0], id
}

// supportStaffSecurityFixture gives integration scenarios a real MFA-enabled
// operator session. Canonical support routes reject privileged sessions until
// staff MFA is enrolled and verified, including moderator and support roles.
func supportStaffSecurityFixture(t *testing.T, f *canonicalAuthFixture, role string) (*http.Cookie, int) {
	t.Helper()
	password := "fixture-staff-password"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	require.NoError(t, err)
	login := "support-staff-" + uuid.NewString()
	var id int
	require.NoError(t, f.f.DB.QueryRow(`INSERT INTO admin_users(id,login,password_hash,role) VALUES($1,$2,$3,$4) RETURNING id`, 100000000+staffFixtureIDs.Add(1), login, string(hash), role).Scan(&id))
	return supportExistingStaffSecurityFixture(t, f, id, login, password), id
}

func supportExistingStaffSecurityFixture(t *testing.T, f *canonicalAuthFixture, id int, login, password string) *http.Cookie {
	t.Helper()
	secret := seedEnabledStaffMFAFixture(t, f, id)
	code, err := auth.TOTP(secret, f.auth.Now().Unix()/30)
	require.NoError(t, err)
	verifiedLogin, _ := json.Marshal(map[string]string{"login": login, "password": password, "code": code})
	loggedIn := f.request("POST", "/api/admin/login", string(verifiedLogin))
	require.Equal(t, http.StatusOK, loggedIn.Code, loggedIn.Body.String())
	require.Len(t, loggedIn.Result().Cookies(), 1)
	return loggedIn.Result().Cookies()[0]
}

func seedEnabledStaffMFAFixture(t *testing.T, f *canonicalAuthFixture, id int) string {
	t.Helper()
	secret, err := auth.NewTOTPSecret()
	require.NoError(t, err)
	encrypted, err := f.auth.Config.MFAKeys.Encrypt(strconv.Itoa(id), secret)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`INSERT INTO admin_mfa(admin_id,secret,enabled,last_counter) VALUES($1,$2,true,0)`, id, encrypted)
	require.NoError(t, err)
	return secret
}
func securityRevision(t *testing.T, f *canonicalAuthFixture, cookie *http.Cookie) string {
	t.Helper()
	w := f.request("GET", "/api/admin/security", "", cookie)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
	var v struct {
		Revision string `json:"revision"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &v))
	require.NotEmpty(t, v.Revision)
	return v.Revision
}

func TestCanonicalMFASetupSessionIsShortScopedAndRequiresFreshOTPLogin(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	vaultConfig, _, _ := newCanonicalVault(t)
	guard, err := vaultConfig.guard(f.auth.Now)
	require.NoError(t, err)
	f.auth.Guard = guard
	f.cfg.Auth.Guard = guard
	require.NoError(t, f.startup.close())
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	f.startup = started
	t.Cleanup(func() { require.NoError(t, started.close()) })

	cookie, id := staffSecurityFixture(t, f, "moderator")
	claims, err := auth.ValidateJWT(cookie.Value, f.auth.Config.JWTAdminSecret)
	require.NoError(t, err)
	require.True(t, claims.MFASetupOnly)
	require.WithinDuration(t, f.now.Add(10*time.Minute), claims.ExpiresAt.Time, time.Second)
	require.Equal(t, "/api/admin", cookie.Path)
	me := f.request("GET", "/api/admin/me", "", cookie)
	require.Equal(t, http.StatusOK, me.Code, me.Body.String())
	require.Contains(t, me.Body.String(), `"initial_setup":true`)
	require.Equal(t, http.StatusForbidden, f.request("GET", "/api/admin/team", "", cookie).Code)

	revision := securityRevision(t, f, cookie)
	setup, _ := json.Marshal(map[string]string{"action": "setup_mfa", "password": "fixture-staff-password", "expected_revision": revision})
	enrollmentResponse := f.request("POST", "/api/admin/security", string(setup), cookie)
	require.Equal(t, http.StatusOK, enrollmentResponse.Code, enrollmentResponse.Body.String())
	var enrollment service.MFAEnrollment
	require.NoError(t, json.Unmarshal(enrollmentResponse.Body.Bytes(), &enrollment))
	code, err := auth.TOTP(enrollment.Secret, f.now.Unix()/30)
	require.NoError(t, err)
	enable, _ := json.Marshal(map[string]string{"action": "enable_mfa", "password": "fixture-staff-password", "code": code, "expected_revision": enrollment.Revision})
	enabled := f.request("POST", "/api/admin/security", string(enable), cookie)
	require.Equal(t, http.StatusOK, enabled.Code, enabled.Body.String())
	require.Contains(t, enabled.Body.String(), `"mfa_setup_complete":true`)
	require.Equal(t, http.StatusUnauthorized, f.request("GET", "/api/admin/me", "", cookie).Code)
	f.advance(31 * time.Second)

	var login string
	require.NoError(t, f.f.DB.QueryRow(`SELECT login FROM admin_users WHERE id=$1`, id).Scan(&login))
	missingCode, _ := json.Marshal(map[string]string{"login": login, "password": "fixture-staff-password"})
	challenge := f.request("POST", "/api/admin/login", string(missingCode))
	require.Equal(t, http.StatusOK, challenge.Code)
	require.Contains(t, challenge.Body.String(), `"mfa_required":true`)
	code, err = auth.TOTP(enrollment.Secret, f.now.Unix()/30)
	require.NoError(t, err)
	validLogin, _ := json.Marshal(map[string]string{"login": login, "password": "fixture-staff-password", "code": code})
	normal := f.request("POST", "/api/admin/login", string(validLogin))
	require.Equal(t, http.StatusOK, normal.Code, normal.Body.String())
	require.Len(t, normal.Result().Cookies(), 1)
	newMe := f.request("GET", "/api/admin/me", "", normal.Result().Cookies()[0])
	require.Equal(t, http.StatusOK, newMe.Code, newMe.Body.String())
	require.Contains(t, newMe.Body.String(), `"initial_setup":false`)
}
func TestCanonicalStaffSecuritySQLSetupSelfRoleCSRFAndClosedJournal(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	cookie, id := staffSecurityFixture(t, f, "moderator")
	require.Equal(t, 401, f.request("GET", "/api/admin/security", "").Code)
	revision := securityRevision(t, f, cookie)
	body, _ := json.Marshal(map[string]string{"action": "setup_mfa", "password": "fixture-staff-password", "expected_revision": revision})
	badOrigin := httptest.NewRequest("POST", "/api/admin/security", strings.NewReader(string(body)))
	badOrigin.Header.Set("Content-Type", "application/json")
	badOrigin.Header.Set("Origin", "https://evil.example")
	badOrigin.AddCookie(cookie)
	deniedOrigin := httptest.NewRecorder()
	f.startup.handler().ServeHTTP(deniedOrigin, badOrigin)
	require.Equal(t, 403, deniedOrigin.Code)
	w := f.request("POST", "/api/admin/security", string(body), cookie)
	require.Equal(t, 200, w.Code, w.Body.String())
	var setup service.MFAEnrollment
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &setup))
	require.NotEmpty(t, setup.Secret)
	require.NotEqual(t, revision, setup.Revision)
	require.Equal(t, 409, f.request("POST", "/api/admin/security", string(body), cookie).Code)
	code, err := auth.TOTP(setup.Secret, f.now.Unix()/30)
	require.NoError(t, err)
	enable, _ := json.Marshal(map[string]string{"action": "enable_mfa", "password": "fixture-staff-password", "code": code, "expected_revision": setup.Revision})
	denied := f.request("POST", "/api/admin/security", string(enable), cookie)
	require.Equal(t, 503, denied.Code)
	var held, enabled bool
	require.NoError(t, f.f.DB.QueryRow(`SELECT recovery_hold FROM security_recovery_state`).Scan(&held))
	require.True(t, held)
	require.NoError(t, f.f.DB.QueryRow(`SELECT enabled FROM admin_mfa WHERE admin_id=$1`, id).Scan(&enabled))
	require.False(t, enabled)
	require.Equal(t, 503, f.request("GET", "/api/admin/security", "", cookie).Code)
}
func TestCanonicalStaffSecuritySQLProtectedMFAAndPasswordUseExistingService(t *testing.T) {
	for _, snapshot := range []bool{false, true} {
		name := "protected"
		if snapshot {
			name = "snapshot"
		}
		t.Run(name, func(t *testing.T) {
			f := newCanonicalAuthFixture(t)
			cfg, vault, _ := newCanonicalVault(t)
			guard, err := cfg.guard(f.auth.Now)
			f.auth.Guard = guard
			f.cfg.Auth.Guard = guard
			if snapshot {
				f.cfg.Auth.Guard = nil
				f.cfg.Auth.SnapshotRestore = true
			}
			require.NoError(t, err)
			clock := f.now
			f.cfg.Auth.Now = func() time.Time { return clock }
			started, err := NewStartup(t.Context(), f.cfg)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, started.close()) })
			f.startup = started
			cookie, id := staffSecurityFixture(t, f, "admin")
			revision := securityRevision(t, f, cookie)
			setupBody, _ := json.Marshal(map[string]string{"action": "setup_mfa", "password": "fixture-staff-password", "expected_revision": revision})
			w := f.request("POST", "/api/admin/security", string(setupBody), cookie)
			require.Equal(t, 200, w.Code, w.Body.String())
			var setup service.MFAEnrollment
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &setup))
			code, err := auth.TOTP(setup.Secret, f.now.Unix()/30)
			require.NoError(t, err)
			enable, _ := json.Marshal(map[string]string{"action": "enable_mfa", "password": "fixture-staff-password", "code": code, "expected_revision": setup.Revision})
			w = f.request("POST", "/api/admin/security", string(enable), cookie)
			require.Equal(t, 200, w.Code, w.Body.String())
			var held, enabled bool
			require.NoError(t, f.f.DB.QueryRow(`SELECT recovery_hold FROM security_recovery_state`).Scan(&held))
			require.False(t, held)
			require.NoError(t, f.f.DB.QueryRow(`SELECT enabled FROM admin_mfa WHERE admin_id=$1`, id).Scan(&enabled))
			require.True(t, enabled)
			vault.mu.Lock()
			objects := len(vault.objects)
			vault.mu.Unlock()
			if snapshot {
				require.Zero(t, objects, "snapshot mode uses no journal")
			} else {
				require.Positive(t, objects, "historical protected-mode fixture only")
			}
			require.Equal(t, 401, f.request("GET", "/api/admin/security", "", cookie).Code, "enabling MFA revokes the previous session")
			clock = clock.Add(30 * time.Second)
			code, err = auth.TOTP(setup.Secret, clock.Unix()/30)
			require.NoError(t, err)
			var login string
			require.NoError(t, f.f.DB.QueryRow(`SELECT login FROM admin_users WHERE id=$1`, id).Scan(&login))
			loginBody, _ := json.Marshal(map[string]string{"login": login, "password": "fixture-staff-password", "code": code})
			loggedIn := f.request("POST", "/api/admin/login", string(loginBody))
			require.Equal(t, 200, loggedIn.Code, loggedIn.Body.String())
			require.Len(t, loggedIn.Result().Cookies(), 1)
			cookie = loggedIn.Result().Cookies()[0]
			clock = clock.Add(30 * time.Second)
			code, err = auth.TOTP(setup.Secret, clock.Unix()/30)
			require.NoError(t, err)
			password, _ := json.Marshal(map[string]string{"action": "password", "password": "fixture-staff-password", "new_password": "fixture-new-staff-password", "code": code, "expected_revision": securityRevision(t, f, cookie)})
			changed := f.request("POST", "/api/admin/security", string(password), cookie)
			require.Equal(t, 200, changed.Code, changed.Body.String())
			require.Equal(t, 401, f.request("GET", "/api/admin/me", "", cookie).Code, "trusted service time must cover future controlled-clock session too")
			var storedHash string
			require.NoError(t, f.f.DB.QueryRow(`SELECT password_hash FROM admin_users WHERE id=$1`, id).Scan(&storedHash))
			require.NoError(t, bcrypt.CompareHashAndPassword([]byte(storedHash), []byte("fixture-new-staff-password")))
			var audits int
			require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM owner_domain_audit WHERE actor_id=$1 AND resource='staff_security'`, id).Scan(&audits))
			require.Equal(t, 3, audits)

		})
	}
}
