package service_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/testutil"
)

func TestOwnerMFARecoveryRootLinkPasswordAndTOTPIsSingleUse(t *testing.T) {
	f := testutil.R1PaidDevices(t, func(ctx context.Context, db *sql.DB) error { return v1candidate.InstallFresh(ctx, db) })
	ctx := context.Background()
	repo := repository.New(f.DB)
	keys, err := auth.NewMFAKeyring("fixture", map[string]string{"fixture": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("r", 32)))})
	require.NoError(t, err)
	password := "owner-recovery-test-password"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	require.NoError(t, err)
	var id int
	require.NoError(t, f.DB.QueryRowContext(ctx, `INSERT INTO admin_users(login,password_hash,role) VALUES('recovery-owner',$1,'admin') RETURNING id`, string(hash)).Scan(&id))
	oldSecret := "JBSWY3DPEHPK3PXP"
	_, err = f.DB.ExecContext(ctx, `INSERT INTO admin_mfa(admin_id,secret,enabled,last_counter) VALUES($1,$2,true,0)`, id, func() string { v, e := keys.Encrypt(strconv.Itoa(id), oldSecret); require.NoError(t, e); return v }())
	require.NoError(t, err)
	plain := make([]byte, 32)
	_, err = rand.Read(plain)
	require.NoError(t, err)
	token := base64.RawURLEncoding.EncodeToString(plain)
	tokenSum := sha256.Sum256([]byte(token))
	tokenHash := hex.EncodeToString(tokenSum[:])
	var epoch string
	epoch = uuid.NewString()
	_, err = f.DB.ExecContext(ctx, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(true,$1,false,clock_timestamp(),1)`, epoch)
	require.NoError(t, err)
	require.NoError(t, v1candidate.IssueOwnerMFARecovery(ctx, f.DB, "recovery-owner", tokenHash, epoch))
	var factors, barriers int
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT count(*) FROM admin_mfa WHERE admin_id=$1`, id).Scan(&factors))
	require.Zero(t, factors)
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT count(*) FROM session_barriers WHERE kind='admin' AND subject=$1`, strconv.Itoa(id)).Scan(&barriers))
	require.Equal(t, 1, barriers)
	security := service.NewAdminSecurityService(repo, repo.AdminUser, keys)
	if _, err = security.StartOwnerMFARecovery(ctx, repo, token, "recovery-owner", "wrong-password"); err != service.ErrOwnerMFARecovery {
		t.Fatalf("wrong password should be denied generically, got %v", err)
	}
	enrollment, err := security.StartOwnerMFARecovery(ctx, repo, token, "recovery-owner", password)
	require.NoError(t, err)
	require.NotEmpty(t, enrollment.Secret)
	require.NotContains(t, enrollment.Secret, "=")
	badCode := "000000"
	if _, valid := auth.ValidateTOTP(enrollment.Secret, badCode, time.Now()); valid {
		badCode = "000001"
	}
	if err = security.CompleteOwnerMFARecovery(ctx, repo, enrollment.StageToken, badCode); err == nil {
		t.Fatal("invalid code must not finish recovery")
	}
	var recoveryRows int
	code, err := auth.TOTP(enrollment.Secret, time.Now().Unix()/30)
	require.NoError(t, err)
	_, err = f.DB.ExecContext(ctx, `CREATE FUNCTION fixture_fail_recovery_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='owner_mfa_recovery_completed' THEN RAISE EXCEPTION 'audit unavailable'; END IF; RETURN NEW; END $$; CREATE TRIGGER fixture_fail_recovery_audit BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION fixture_fail_recovery_audit()`)
	require.NoError(t, err)
	require.Error(t, security.CompleteOwnerMFARecovery(ctx, repo, enrollment.StageToken, code))
	var beforeRetry int
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT count(*) FROM admin_mfa WHERE admin_id=$1`, id).Scan(&beforeRetry))
	require.Zero(t, beforeRetry)
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT count(*) FROM owner_mfa_recovery WHERE admin_id=$1`, id).Scan(&recoveryRows))
	require.Equal(t, 1, recoveryRows)
	_, err = f.DB.ExecContext(ctx, `DROP TRIGGER fixture_fail_recovery_audit ON admin_audit; DROP FUNCTION fixture_fail_recovery_audit()`)
	require.NoError(t, err)
	require.NoError(t, security.CompleteOwnerMFARecovery(ctx, repo, enrollment.StageToken, code))
	require.ErrorIs(t, security.CompleteOwnerMFARecovery(ctx, repo, enrollment.StageToken, code), service.ErrOwnerMFARecovery)
	var enabled bool
	var encrypted string
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT enabled,secret FROM admin_mfa WHERE admin_id=$1`, id).Scan(&enabled, &encrypted))
	require.True(t, enabled)
	newSecret, err := keys.Decrypt(strconv.Itoa(id), encrypted)
	require.NoError(t, err)
	require.Equal(t, enrollment.Secret, newSecret)
	nextCode, err := auth.TOTP(enrollment.Secret, time.Now().Unix()/30+1)
	require.NoError(t, err)
	require.NoError(t, security.VerifySecondFactor(ctx, id, nextCode))
	var audits int
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT count(*) FROM owner_mfa_recovery WHERE admin_id=$1`, id).Scan(&recoveryRows))
	require.Zero(t, recoveryRows)
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT count(*) FROM admin_audit WHERE action='owner_mfa_recovery_completed' AND safe_diff->>'admin_id'=$1`, strconv.Itoa(id)).Scan(&audits))
	require.Equal(t, 1, audits)
}
