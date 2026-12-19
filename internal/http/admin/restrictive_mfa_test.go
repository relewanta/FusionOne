package admin

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"path/filepath"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/recovery"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/testutil"
	"strconv"
	"testing"
	"time"
)

func TestRestrictiveMFAActualSQLProofBeforeRecordSingleConsumptionAndOutage(t *testing.T) {
	for _, action := range []string{"enable_mfa", "disable_mfa"} {
		for _, outage := range []bool{false, true} {
			name := action + "/success"
			if outage {
				name = action + "/outage"
			}
			t.Run(name, func(t *testing.T) {
				_, h, ctx, id := restrictiveSecurityLab(t)
				f := testutil.R1PaidDevices(t, v1candidate.InstallFresh)
				now := time.Now().UTC().Truncate(time.Second)
				clock := func() time.Time { return now }
				epoch := uuid.NewString()
				skew := time.Second
				_, err := f.DB.Exec(`INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(true,$1,false,$2,1)`, epoch, now.Add(-time.Minute))
				require.NoError(t, err)
				reader, err := v1candidate.NewRestoreSessionReader(f.DB, &skew)
				require.NoError(t, err)
				keys, err := auth.NewMFAKeyring("v1", map[string]string{"v1": base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))})
				require.NoError(t, err)
				const secret = "JBSWY3DPEHPK3PXP"
				cipher, err := keys.Encrypt(strconv.Itoa(id), secret)
				require.NoError(t, err)
				stored, err := h.repo.StorePendingMFA(ctx, id, cipher)
				require.NoError(t, err)
				require.True(t, stored)
				enabledBefore := action == "disable_mfa"
				if enabledBefore {
					ok, e := h.repo.EnablePendingMFA(ctx, id, cipher, 0)
					require.NoError(t, e)
					require.True(t, ok)
				}
				local, err := recovery.NewLocalStore(filepath.Join(t.TempDir(), "vault"))
				require.NoError(t, err)
				t.Cleanup(func() { _ = local.Close() })
				vault := &restrictiveVault{LocalStore: local, outage: outage}
				vault.before = func() {
					m, e := h.repo.AdminMFA(t.Context(), id)
					require.NoError(t, e)
					require.Equal(t, enabledBefore, m.Enabled, "confirmed intent must precede actual MFA mutation")
				}
				key, err := rsa.GenerateKey(rand.Reader, 3072)
				require.NoError(t, err)
				sealer, err := recovery.NewSealer(&key.PublicKey, []byte("0123456789abcdef0123456789abcdef"))
				require.NoError(t, err)
				guard, err := recovery.NewGuard(sealer, vault, "VAULT-01")
				require.NoError(t, err)
				records := 0
				journal, err := recovery.NewSecurityJournal(guard, func(_ context.Context, i recovery.SecurityIntent) error {
					require.Equal(t, "auth_revision", i.Kind)
					records++
					return nil
				}, clock)
				require.NoError(t, err)
				h.security = service.NewAdminSecurityService(h.repo, h.repo.AdminUser, keys)
				h.security, err = h.security.WithR1Restrictions(&service.AdminRestrictions{Journal: journal, Emergency: reader.EmergencySecurity, Source: reader, Now: clock})
				require.NoError(t, err)
				command := securityCommand(t, h, ctx, id, action)
				command.Code = "invalid"
				_, err = h.security.Apply(ctx, id, command)
				require.Error(t, err)
				require.Zero(t, records, "wrong current/enrollment proof must not record")
				command.Code, err = auth.TOTP(secret, now.Unix()/30)
				require.NoError(t, err)
				result, err := h.security.Apply(ctx, id, command)
				if outage {
					require.ErrorIs(t, err, recovery.ErrSecurityPending)
					require.Nil(t, result)
					m, e := h.repo.AdminMFA(ctx, id)
					require.NoError(t, e)
					require.Equal(t, enabledBefore, m.Enabled)
					require.Equal(t, cipher, m.EncryptedSecret)
					p, e := reader.ReadSessionPolicy(ctx)
					require.NoError(t, e)
					require.True(t, p.Hold)
					require.Equal(t, epoch, p.Epoch)
					var pending int
					require.NoError(t, h.repo.DB().QueryRow(`SELECT count(*) FROM security_restrictions WHERE kind='auth_revision' AND protection_state='pending'`).Scan(&pending))
					require.Equal(t, 1, pending)
				} else {
					require.NoError(t, err)
					require.True(t, result.Success)
					require.Equal(t, 1, records)
					m, e := h.repo.AdminMFA(ctx, id)
					require.NoError(t, e)
					if action == "enable_mfa" {
						require.True(t, m.Enabled)
						require.Equal(t, cipher, m.EncryptedSecret)
						var counter int64
						require.NoError(t, h.repo.DB().QueryRow(`SELECT last_counter FROM admin_mfa WHERE admin_id=$1`, id).Scan(&counter))
						require.Equal(t, now.Unix()/30, counter)
						current, e := h.repo.StaffSecuritySnapshot(ctx, id)
						require.NoError(t, e)
						command.Action = "disable_mfa"
						command.ExpectedRevision = current.Revision
						_, e = h.security.Apply(ctx, id, command)
						require.ErrorIs(t, e, service.ErrSecondFactorReused)
						require.Equal(t, 1, records, "consumed proof cannot authorize another recorded command")
					} else {
						require.Nil(t, m)
					}
				}
				plain, err := keys.Decrypt(strconv.Itoa(id), cipher)
				require.NoError(t, err)
				require.Equal(t, secret, plain, "MFA encryption key is never rotated to revoke auth")
			})
		}
	}
}
