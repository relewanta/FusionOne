package v1candidate

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	osexec "os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/repository"
)

func TestCanonicalMFARewrapSQLAtomicCASAndCLI(t *testing.T) {
	db, _ := catalogDB(t)
	ctx := context.Background()
	key := func(b string) string { return base64.StdEncoding.EncodeToString([]byte(strings.Repeat(b, 32))) }
	keys := map[string]string{"k1": key("a"), "k2": key("b"), "k3": key("c")}
	old, err := auth.NewMFAKeyring("k1", keys)
	require.NoError(t, err)
	next, err := auth.NewMFAKeyring("k2", keys)
	require.NoError(t, err)
	var admin int
	require.NoError(t, db.QueryRow(`INSERT INTO admin_users(login,password_hash,role) VALUES('rotation-owner','fixture','admin') RETURNING id`).Scan(&admin))
	wrapped, err := old.Encrypt(strconv.Itoa(admin), "JBSWY3DPEHPK3PXP")
	require.NoError(t, err)
	replacement, err := next.Rewrap(strconv.Itoa(admin), wrapped)
	require.NoError(t, err)
	exec(t, db, `INSERT INTO admin_mfa VALUES($1,$2,true,123)`, admin, wrapped)
	exec(t, db, `INSERT INTO security_recovery_state VALUES(true,$1,true,NULL,1)`, id(88001))

	t.Run("concurrent_CAS_and_secret_free_audit", func(t *testing.T) {
		var wg sync.WaitGroup
		results := make(chan bool, 2)
		errs := make(chan error, 2)
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				changed, err := RewrapCanonicalMFA(ctx, db, admin, wrapped, replacement)
				results <- changed
				errs <- err
			}()
		}
		wg.Wait()
		close(results)
		close(errs)
		for err := range errs {
			require.NoError(t, err)
		}
		changes := 0
		for changed := range results {
			if changed {
				changes++
			}
		}
		require.Equal(t, 1, changes)
		var audit []byte
		require.NoError(t, db.QueryRow(`SELECT safe_diff FROM admin_audit WHERE action='mfa_key_rewrapped'`).Scan(&audit))
		require.JSONEq(t, `{"admin_id":"`+strconv.Itoa(admin)+`"}`, string(audit))
	})

	t.Run("actual_CLI_dry_run_apply_and_retained_key_recovery", func(t *testing.T) {
		binary := os.Getenv("T011_MFA_REWRAP_BINARY")
		require.NotEmpty(t, binary, "explicit freshly built offline CLI fixture required")
		var database string
		require.NoError(t, db.QueryRow(`SELECT current_database()`).Scan(&database))
		rawKeys, err := json.Marshal(keys)
		require.NoError(t, err)
		dsn := strings.Replace(catalogDSN, "/fusion_p014?", "/"+database+"?", 1)
		run := func(apply bool) {
			args := []string{"--canonical", "--admin-id", strconv.Itoa(admin)}
			if apply {
				args = append(args, "--apply")
			}
			cmd := osexec.Command(binary, args...)
			cmd.Env = []string{"PATH=/usr/bin:/bin", "GOMAXPROCS=1", "MFA_ROTATION_DATABASE_URL=" + dsn, "MFA_ACTIVE_KEY_ID=k3", "MFA_ENCRYPTION_KEYS=" + string(rawKeys)}
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, string(out))
			for _, secret := range []string{wrapped, replacement, string(rawKeys), "JBSWY3DPEHPK3PXP"} {
				require.NotContains(t, string(out), secret)
			}
		}
		run(false)
		var saved string
		require.NoError(t, db.QueryRow(`SELECT secret FROM admin_mfa WHERE admin_id=$1`, admin).Scan(&saved))
		require.Equal(t, replacement, saved)
		run(true)
		require.NoError(t, db.QueryRow(`SELECT secret FROM admin_mfa WHERE admin_id=$1`, admin).Scan(&saved))
		require.True(t, strings.HasPrefix(saved, "mfa1:k3:"))
		retained, err := auth.NewMFAKeyring("k1", map[string]string{"k1": keys["k1"]})
		require.NoError(t, err)
		secret, err := retained.Decrypt(strconv.Itoa(admin), wrapped)
		require.NoError(t, err, "backup envelope with separately retained old key remains recoverable")
		at := time.Unix(1800000000, 0)
		code, err := auth.TOTP(secret, at.Unix()/30)
		require.NoError(t, err)
		_, valid := auth.ValidateTOTP(secret, code, at)
		require.True(t, valid)
	})

	t.Run("audit_failure_rolls_back_CAS", func(t *testing.T) {
		var before string
		require.NoError(t, db.QueryRow(`SELECT secret FROM admin_mfa WHERE admin_id=$1`, admin).Scan(&before))
		rotated, err := next.Rewrap(strconv.Itoa(admin), before)
		require.NoError(t, err)
		exec(t, db, `CREATE FUNCTION reject_rotation_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture audit unavailable'; END $$; CREATE TRIGGER reject_rotation_audit BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION reject_rotation_audit()`)
		// Adopt this deliberately fault-injected fixture catalog so Verify passes
		// and the test exercises rollback at INSERT, not an earlier drift refusal.
		hash, err := catalogHash(ctx, db)
		require.NoError(t, err)
		exec(t, db, `UPDATE schema_fingerprint SET catalog_hash=$1`, hash)
		changed, err := RewrapCanonicalMFA(ctx, db, admin, before, rotated)
		require.Error(t, err)
		require.False(t, changed)
		var after string
		require.NoError(t, db.QueryRow(`SELECT secret FROM admin_mfa WHERE admin_id=$1`, admin).Scan(&after))
		require.Equal(t, before, after)
	})
	var held, enabled bool
	var epoch string
	var counter, audits int
	require.NoError(t, db.QueryRow(`SELECT recovery_hold,restore_epoch::text FROM security_recovery_state WHERE singleton`).Scan(&held, &epoch))
	require.True(t, held)
	require.Equal(t, id(88001), epoch)
	require.NoError(t, db.QueryRow(`SELECT enabled,last_counter FROM admin_mfa WHERE admin_id=$1`, admin).Scan(&enabled, &counter))
	require.True(t, enabled)
	require.Equal(t, 123, counter)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='mfa_key_rewrapped'`).Scan(&audits))
	require.Equal(t, 2, audits)
}

func TestCanonicalOwnerMFARecoveryRevokesSessionsAndAuditsAtomically(t *testing.T) {
	db, _ := catalogDB(t)
	ctx := context.Background()
	var admin int
	require.NoError(t, db.QueryRow(`INSERT INTO admin_users(login,password_hash,role) VALUES('recovery-owner','fixture','admin') RETURNING id`).Scan(&admin))
	const ciphertext = "mfa1:fixture:synthetic-ciphertext"
	exec(t, db, `INSERT INTO admin_mfa(admin_id,secret,enabled,last_counter) VALUES($1,$2,true,123)`, admin, ciphertext)
	secret := strings.Repeat("not-an-otp", 2)
	token, err := auth.GenerateJWT(strings.Repeat("a", 40), admin, "recovery-owner", "admin")
	require.NoError(t, err)
	claims, err := auth.ValidateJWT(token, strings.Repeat("a", 40))
	require.NoError(t, err)
	repo := repository.New(db)
	revoked, err := repo.SessionRevoked(ctx, token, "admin", strconv.Itoa(admin), claims.SessionIssuedAt())
	require.NoError(t, err)
	require.False(t, revoked)

	require.Error(t, ResetOwnerMFAForLocalRecovery(ctx, db, "recovery-owner", "recovery-owner"), "service account target is refused")
	_, err = db.Exec(`CREATE FUNCTION reject_owner_mfa_recovery_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture audit unavailable'; END $$; CREATE TRIGGER reject_owner_mfa_recovery_audit BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION reject_owner_mfa_recovery_audit()`)
	require.NoError(t, err)
	hash, err := catalogHash(ctx, db)
	require.NoError(t, err)
	exec(t, db, `UPDATE schema_fingerprint SET catalog_hash=$1`, hash)
	require.Error(t, ResetOwnerMFAForLocalRecovery(ctx, db, "recovery-owner", "service-account"))
	var enabled bool
	require.NoError(t, db.QueryRow(`SELECT enabled FROM admin_mfa WHERE admin_id=$1`, admin).Scan(&enabled))
	require.True(t, enabled, "audit failure must roll back the reset")
	var barrierCount int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM session_barriers WHERE kind='admin' AND subject=$1`, strconv.Itoa(admin)).Scan(&barrierCount))
	require.Zero(t, barrierCount)
	_, err = db.Exec(`DROP TRIGGER reject_owner_mfa_recovery_audit ON admin_audit; DROP FUNCTION reject_owner_mfa_recovery_audit()`)
	require.NoError(t, err)
	hash, err = catalogHash(ctx, db)
	require.NoError(t, err)
	exec(t, db, `UPDATE schema_fingerprint SET catalog_hash=$1`, hash)

	require.NoError(t, ResetOwnerMFAForLocalRecovery(ctx, db, "recovery-owner", "service-account"))
	var rows int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM admin_mfa WHERE admin_id=$1`, admin).Scan(&rows))
	require.Zero(t, rows)
	revoked, err = repo.SessionRevoked(ctx, token, "admin", strconv.Itoa(admin), claims.SessionIssuedAt())
	require.NoError(t, err)
	require.True(t, revoked)
	var audit string
	require.NoError(t, db.QueryRow(`SELECT safe_diff::text FROM admin_audit WHERE action='owner_mfa_reset'`).Scan(&audit))
	require.JSONEq(t, `{"admin_id":"`+strconv.Itoa(admin)+`"}`, audit)
	require.NotContains(t, audit, ciphertext)
	require.NotContains(t, audit, secret)
}
