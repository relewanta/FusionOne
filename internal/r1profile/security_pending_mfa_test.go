package r1profile

import (
	"encoding/base64"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/testutil"
	"strconv"
	"testing"
	"time"
)

func TestOfflinePendingMFAHoldEpochFailureAndEnabledPreservation(t *testing.T) {
	f := testutil.R1PaidDevices(t, v1candidate.InstallFresh)
	repo := repository.New(testutil.Postgres(t))
	epoch := uuid.NewString()
	_, err := f.DB.Exec(`INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(true,$1,false,$2,1)`, epoch, time.Now().Add(-time.Minute))
	require.NoError(t, err)
	skew := time.Second
	reader, err := v1candidate.NewRestoreSessionReader(f.DB, &skew)
	require.NoError(t, err)
	sink, err := NewOfflineSecuritySink(reader, repo)
	require.NoError(t, err)
	keys, err := auth.NewMFAKeyring("v1", map[string]string{"v1": base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))})
	require.NoError(t, err)
	var ids []int
	var enabledCipher string
	for i, enabled := range []bool{false, true} {
		a := &repository.AdminUser{Login: "pending-fixture-" + strconv.Itoa(i), PasswordHash: "synthetic", Role: "admin", Name: "Synthetic"}
		require.NoError(t, repo.AdminUser.Create(t.Context(), a))
		cipher, err := keys.Encrypt(strconv.Itoa(a.ID), "JBSWY3DPEHPK3PXP")
		require.NoError(t, err)
		_, err = repo.DB().Exec(`INSERT INTO admin_mfa(admin_id,secret,enabled,last_counter) VALUES($1,$2,$3,42)`, a.ID, cipher, enabled)
		require.NoError(t, err)
		ids = append(ids, a.ID)
		if enabled {
			enabledCipher = cipher
		}
	}
	// Rejected epochs close ingress, but cannot perform legacy cleanup.
	require.Error(t, sink.HoldSecurityRecovery(t.Context(), uuid.NewString()))
	m, err := repo.AdminMFA(t.Context(), ids[0])
	require.NoError(t, err)
	require.NotNil(t, m)
	p, err := reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	require.True(t, p.Hold)
	require.Equal(t, epoch, p.Epoch)
	// A legacy failure cannot leave a successful/partially open recovery phase.
	_, err = repo.DB().Exec(`CREATE FUNCTION reject_pending_cleanup() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic cleanup failure'; END $$; CREATE TRIGGER reject_pending_cleanup BEFORE DELETE ON admin_mfa FOR EACH ROW EXECUTE FUNCTION reject_pending_cleanup()`)
	require.NoError(t, err)
	require.Error(t, sink.HoldSecurityRecovery(t.Context(), epoch))
	p, err = reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	require.True(t, p.Hold)
	_, err = repo.DB().Exec(`DROP TRIGGER reject_pending_cleanup ON admin_mfa`)
	require.NoError(t, err)
	require.NoError(t, sink.HoldSecurityRecovery(t.Context(), epoch))
	require.NoError(t, sink.HoldSecurityRecovery(t.Context(), epoch))
	m, err = repo.AdminMFA(t.Context(), ids[0])
	require.NoError(t, err)
	require.Nil(t, m)
	ok, err := repo.EnablePendingMFA(t.Context(), ids[0], "old-cipher", 43)
	require.NoError(t, err)
	require.False(t, ok)
	m, err = repo.AdminMFA(t.Context(), ids[1])
	require.NoError(t, err)
	require.True(t, m.Enabled)
	require.Equal(t, enabledCipher, m.EncryptedSecret)
	plain, err := keys.Decrypt(strconv.Itoa(ids[1]), m.EncryptedSecret)
	require.NoError(t, err)
	require.Equal(t, "JBSWY3DPEHPK3PXP", plain)
	var counter int64
	require.NoError(t, repo.DB().QueryRow(`SELECT last_counter FROM admin_mfa WHERE admin_id=$1`, ids[1]).Scan(&counter))
	require.EqualValues(t, 42, counter)
	p, err = reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	require.True(t, p.Hold)
	require.Equal(t, epoch, p.Epoch)
}
