package admin

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"net/http"
	"net/http/httptest"
	"os"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"strconv"
	"strings"
	"testing"
	"time"
)

func securityLab(t *testing.T) (*sql.DB, *Handler, context.Context, int) {
	t.Helper()
	db, h, ctx := ownerOperationsLab(t)
	id := mustOwnerID(t, ctx)
	keys, err := auth.NewMFAKeyring("v1", map[string]string{"v1": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("s", 32)))})
	require.NoError(t, err)
	h.cfg = &config.Config{JWTAdminSecret: strings.Repeat("o", 40), MFAKeys: keys}
	hash, err := bcrypt.GenerateFromPassword([]byte("unchanged-password-fixture"), bcrypt.MinCost)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE admin_users SET password_hash=$2 WHERE id=$1`, id, string(hash))
	require.NoError(t, err)
	h.security = service.NewAdminSecurityService(h.repo, h.repo.AdminUser, keys)
	return db, h, ctx, id
}
func securityCommand(t *testing.T, h *Handler, ctx context.Context, id int, action string) service.AdminSecurityCommand {
	t.Helper()
	snapshot, err := h.repo.StaffSecuritySnapshot(ctx, id)
	require.NoError(t, err)
	return service.AdminSecurityCommand{Action: action, Password: "unchanged-password-fixture", NewPassword: "replacement-password-fixture", ExpectedRevision: snapshot.Revision}
}
func TestOwnerMutationSQLSecurityAtomicityAndPrivacy(t *testing.T) {
	for _, action := range []string{"setup_mfa", "enable_mfa", "disable_mfa", "password", "revoke_all"} {
		t.Run(action, func(t *testing.T) {
			db, h, ctx, id := securityLab(t)
			secret := "JBSWY3DPEHPK3PXP"
			if action == "enable_mfa" || action == "disable_mfa" {
				encrypted, err := h.cfg.MFAKeys.Encrypt(strconv.Itoa(id), secret)
				require.NoError(t, err)
				ok, err := h.repo.StorePendingMFA(ctx, id, encrypted)
				require.NoError(t, err)
				require.True(t, ok)
			}
			cmd := securityCommand(t, h, ctx, id, action)
			if action == "enable_mfa" {
				var err error
				cmd.Code, err = auth.TOTP(secret, time.Now().Unix()/30)
				require.NoError(t, err)
			}
			_, err := db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_security_failure CHECK(resource<>'staff_security') NOT VALID`)
			require.NoError(t, err)
			result, err := h.security.Apply(ctx, id, cmd)
			require.Error(t, err)
			require.Nil(t, result)
			snapshot, err := h.repo.StaffSecuritySnapshot(ctx, id)
			require.NoError(t, err)
			require.Equal(t, cmd.ExpectedRevision, snapshot.Revision)
			var n int
			require.NoError(t, db.QueryRow(`SELECT count(*) FROM session_barriers WHERE kind='admin' AND subject=$1`, strconv.Itoa(id)).Scan(&n))
			require.Zero(t, n)
			u, err := h.repo.AdminUser.GetByID(ctx, id)
			require.NoError(t, err)
			require.NoError(t, bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(cmd.Password)))
			_, err = db.Exec(`ALTER TABLE owner_domain_audit DROP CONSTRAINT synthetic_security_failure`)
			require.NoError(t, err)
			result, err = h.security.Apply(ctx, id, cmd)
			require.NoError(t, err)
			require.NotEmpty(t, result.Revision)
			require.NotEqual(t, cmd.ExpectedRevision, result.Revision)
			require.NoError(t, db.QueryRow(`SELECT count(*) FROM owner_domain_audit WHERE resource='staff_security'`).Scan(&n))
			require.Equal(t, 1, n)
			var audit string
			require.NoError(t, db.QueryRow(`SELECT row_to_json(a)::text FROM owner_domain_audit a WHERE resource='staff_security'`).Scan(&audit))
			for _, excluded := range []string{cmd.Password, cmd.NewPassword, secret, "ciphertext", "v1:", result.Secret} {
				if excluded != "" && excluded != "v1:" {
					require.NotContains(t, audit, excluded)
				}
			}
			require.Contains(t, audit, "security_"+action)
		})
	}
}
func TestOwnerMutationSQLSecurityMFAReplaySurvivesAuditFailure(t *testing.T) {
	db, h, ctx, id := securityLab(t)
	secret := "JBSWY3DPEHPK3PXP"
	encrypted, err := h.cfg.MFAKeys.Encrypt(strconv.Itoa(id), secret)
	require.NoError(t, err)
	ok, err := h.repo.StorePendingMFA(ctx, id, encrypted)
	require.NoError(t, err)
	require.True(t, ok)
	counter := time.Now().Unix() / 30
	ok, err = h.repo.EnablePendingMFA(ctx, id, encrypted, counter-1)
	require.NoError(t, err)
	require.True(t, ok)
	cmd := securityCommand(t, h, ctx, id, "disable_mfa")
	cmd.Code, err = auth.TOTP(secret, counter)
	require.NoError(t, err)
	_, err = db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_security_failure CHECK(resource<>'staff_security') NOT VALID`)
	require.NoError(t, err)
	_, err = h.security.Apply(ctx, id, cmd)
	require.Error(t, err)
	record, err := h.repo.AdminMFA(ctx, id)
	require.NoError(t, err)
	require.True(t, record.Enabled)
	var stored int64
	require.NoError(t, db.QueryRow(`SELECT last_counter FROM admin_mfa WHERE admin_id=$1`, id).Scan(&stored))
	require.Equal(t, counter, stored, "authentication OTP remains consumed, domain mutation rolled back")
	_, err = db.Exec(`ALTER TABLE owner_domain_audit DROP CONSTRAINT synthetic_security_failure`)
	require.NoError(t, err)
	_, err = h.security.Apply(ctx, id, cmd)
	require.ErrorIs(t, err, service.ErrSecondFactorReused)
}

func TestOwnerMutationSQLSecurityABAAndWaitRevocation(t *testing.T) {
	for _, kind := range []string{"password_aba", "mfa_aba", "token_revoke", "role_revoke"} {
		t.Run(kind, func(t *testing.T) {
			db, h, ctx, id := securityLab(t)
			cmd := securityCommand(t, h, ctx, id, "setup_mfa")
			blocker, err := db.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer blocker.Rollback()
			_, err = blocker.Exec(`SELECT id FROM admin_users WHERE id=$1 FOR UPDATE`, id)
			require.NoError(t, err)
			token := "synthetic-security-token"
			now := time.Now().UTC()
			p := actor.FromContext(ctx).WithStaffSession(repository.SessionTokenDigest(token), now.Add(-time.Minute), now.Add(time.Hour))
			bound := actor.WithContext(ctx, p)
			result := make(chan error, 1)
			go func() { _, err := h.security.Apply(bound, id, cmd); result <- err }()
			require.Eventually(t, func() bool {
				var n int
				e := db.QueryRow(`SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE 'SELECT id FROM admin_users WHERE id=%role IN%FOR UPDATE'`).Scan(&n)
				return e == nil && n == 1
			}, 3*time.Second, 10*time.Millisecond)
			expected := repository.ErrOwnerOperationConflict
			switch kind {
			case "password_aba":
				var original string
				require.NoError(t, blocker.QueryRow(`SELECT password_hash FROM admin_users WHERE id=$1`, id).Scan(&original))
				_, err = blocker.Exec(`UPDATE admin_users SET password_hash='synthetic-other' WHERE id=$1`, id)
				require.NoError(t, err)
				_, err = blocker.Exec(`UPDATE admin_users SET password_hash=$2 WHERE id=$1`, id, original)
				require.NoError(t, err)
			case "mfa_aba":
				_, err = blocker.Exec(`INSERT INTO admin_mfa(admin_id,secret) VALUES($1,'synthetic-pending')`, id)
				require.NoError(t, err)
				_, err = blocker.Exec(`DELETE FROM admin_mfa WHERE admin_id=$1`, id)
				require.NoError(t, err)
			case "role_revoke":
				_, err = blocker.Exec(`UPDATE admin_users SET role='viewer' WHERE id=$1`, id)
				require.NoError(t, err)
				expected = actor.ErrForbidden
			case "token_revoke":
				require.NoError(t, h.repo.RevokeSession(ctx, token, now.Add(time.Hour)))
				expected = actor.ErrForbidden
			}
			require.NoError(t, blocker.Commit())
			require.ErrorIs(t, <-result, expected)
			var n int
			require.NoError(t, db.QueryRow(`SELECT count(*) FROM owner_domain_audit WHERE resource='staff_security'`).Scan(&n))
			require.Zero(t, n)
		})
	}
}
func TestOwnerMutationSQLSecurityHTTPPreconditionsAndModerator(t *testing.T) {
	db, h, ctx, id := securityLab(t)
	addr := os.Getenv("INTEGRATION_REDIS_ADDR")
	require.Equal(t, "redis:6379", addr)
	h.state = state.New(addr)
	defer h.state.Client().Close()
	// Exact own disposable rate-limit key only; no Redis flush/global cleanup.
	rateKey := "ratelimit:ip:security:" + strconv.Itoa(id)
	require.NoError(t, h.state.Client().Del(ctx, rateKey).Err())
	defer h.state.Client().Del(ctx, rateKey)
	_, err := db.Exec(`UPDATE admin_users SET role='moderator' WHERE id=$1`, id)
	require.NoError(t, err)
	token, err := auth.GenerateJWT(h.cfg.JWTAdminSecret, id, "fixture", "moderator")
	require.NoError(t, err)
	call := func(method, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/admin/security", strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
		w := httptest.NewRecorder()
		middleware.AdminAuth(h.cfg.JWTAdminSecret, h.HandleSecurity, h.repo.AdminUser)(w, r)
		return w
	}
	require.Equal(t, 428, call("POST", `{"action":"setup_mfa","password":"unchanged-password-fixture"}`).Code)
	get := call("GET", "")
	require.Equal(t, 200, get.Code)
	var snapshot repository.StaffSecurityState
	require.NoError(t, json.Unmarshal(get.Body.Bytes(), &snapshot))
	body, _ := json.Marshal(map[string]string{"action": "setup_mfa", "password": "unchanged-password-fixture", "expected_revision": snapshot.Revision})
	first := call("POST", string(body))
	require.Equal(t, 200, first.Code)
	var result service.MFAEnrollment
	require.NoError(t, json.Unmarshal(first.Body.Bytes(), &result))
	require.NotEmpty(t, result.Secret)
	require.NotEmpty(t, result.Revision)
	require.Equal(t, 409, call("POST", string(body)).Code)
	require.NotEqual(t, snapshot.Revision, result.Revision)
}

func TestOwnerMutationSQLSecurityOfflineRewrap(t *testing.T) {
	db, h, ctx, id := securityLab(t)
	old, err := h.cfg.MFAKeys.Encrypt(strconv.Itoa(id), "JBSWY3DPEHPK3PXP")
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO admin_mfa(admin_id,secret,enabled,last_counter) VALUES($1,$2,TRUE,42)`, id, old)
	require.NoError(t, err)
	ring, err := auth.NewMFAKeyring("v2", map[string]string{"v1": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("s", 32))), "v2": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("r", 32)))})
	require.NoError(t, err)
	replacement, err := ring.Rewrap(strconv.Itoa(id), old)
	require.NoError(t, err)
	before, err := h.repo.StaffSecuritySnapshot(ctx, id)
	require.NoError(t, err)
	ok, err := h.repo.RewrapAdminMFA(ctx, id, old, replacement)
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = h.repo.RewrapAdminMFA(ctx, id, old, old)
	require.NoError(t, err)
	require.False(t, ok)
	var actual string
	var enabled bool
	var counter int64
	require.NoError(t, db.QueryRow(`SELECT secret,enabled,last_counter FROM admin_mfa WHERE admin_id=$1`, id).Scan(&actual, &enabled, &counter))
	require.Equal(t, replacement, actual)
	require.True(t, enabled)
	require.Equal(t, int64(42), counter)
	_, err = ring.Decrypt(strconv.Itoa(id), actual)
	require.NoError(t, err)
	after, err := h.repo.StaffSecuritySnapshot(ctx, id)
	require.NoError(t, err)
	require.NotEqual(t, before.Revision, after.Revision)
	var n int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM admin_audit_events WHERE method='OFFLINE' AND path='/maintenance/mfa/key-rewrap'`).Scan(&n))
	require.Equal(t, 1, n)
	_, err = db.Exec(`ALTER TABLE admin_audit_events ADD CONSTRAINT synthetic_offline_failure CHECK(method<>'OFFLINE') NOT VALID`)
	require.NoError(t, err)
	alternative, err := ring.Rewrap(strconv.Itoa(id), actual)
	require.NoError(t, err)
	ok, err = h.repo.RewrapAdminMFA(ctx, id, actual, alternative)
	require.Error(t, err)
	require.False(t, ok)
	record, err := h.repo.AdminMFA(ctx, id)
	require.NoError(t, err)
	require.Equal(t, actual, record.EncryptedSecret)
	final, err := h.repo.StaffSecuritySnapshot(ctx, id)
	require.NoError(t, err)
	require.Equal(t, after.Revision, final.Revision)
}
