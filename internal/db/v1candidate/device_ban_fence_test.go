package v1candidate

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Synthetic authorities prove local safety only, never native device identity.
func insertDeviceBan(t *testing.T, f queueFixture, protection string) {
	t.Helper()
	exec(t, f.a.db, `INSERT INTO security_restrictions(operation_id,subject_kind,subject_id,revision,kind,payload_hash,restore_epoch,protection_state) VALUES($1,'user',$2,1,'ban',$3,$4,$5)`, uuid.NewString(), f.c.OwnerID, strings.Repeat("b", 64), f.epoch, protection)
}

func TestDeviceAdmissionSQLJournalBanFencesReplayAndBothDesiredPaths(t *testing.T) {
	for _, protection := range []string{"pending", "confirmed"} {
		t.Run(protection, func(t *testing.T) {
			f, s := admissionFixture(t)
			original := deviceRequest(f, 0, f.ordinary, 0)
			_, err := s.Admit(t.Context(), original)
			require.NoError(t, err)
			insertDeviceBan(t, f, protection)
			for _, identity := range []string{f.ordinary, f.bypass} {
				replay := original
				replay.IdentityID = identity
				_, err = s.Admit(t.Context(), replay)
				require.ErrorIs(t, err, ErrDeviceAdmission)
				_, err = s.Admit(t.Context(), deviceRequest(f, 1, identity, currentDeviceRevision(t, f)))
				require.ErrorIs(t, err, ErrDeviceAdmission)
			}
			_, err = f.a.ReadTerms(t.Context(), f.c.OwnerID)
			require.NoError(t, err)
			var count int
			var state string
			require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM registered_devices WHERE user_id=$1`, f.c.OwnerID).Scan(&count))
			require.Equal(t, 1, count)
			require.NoError(t, f.a.db.QueryRow(`SELECT access_state FROM users WHERE id=$1`, f.c.OwnerID).Scan(&state))
			require.Equal(t, "enabled", state, "journal restriction suffices before account reconciliation")
			for _, identity := range []string{f.ordinary, f.bypass} {
				var raw []byte
				require.NoError(t, f.a.db.QueryRow(`SELECT desired FROM vpn_projection WHERE identity_id=$1`, identity).Scan(&raw))
				target, err := decodeVPN(raw)
				require.NoError(t, err)
				require.False(t, target.Native.Enabled)
				require.True(t, target.AdmissionBlocked)
			}
		})
	}
}

func TestNativeDispatchSQLJournalBanFencesOldEnableAndLateCompletion(t *testing.T) {
	for _, protection := range []string{"pending", "confirmed"} {
		for _, boundary := range []string{"before_dispatch", "after_dispatch"} {
			t.Run(protection+"/"+boundary, func(t *testing.T) {
				f, d := dispatchFixture(t)
				scope, err := f.q.Claim(t.Context(), f.ordinary)
				require.NoError(t, err)
				require.True(t, scope.Desired.Native.Enabled)
				var receipt VPNCompletion
				if boundary == "after_dispatch" {
					receipt, err = d.Write(t.Context(), scope)
					require.NoError(t, err)
				}
				insertDeviceBan(t, f, protection)
				if boundary == "before_dispatch" {
					_, err = f.a.ReadTerms(t.Context(), f.c.OwnerID)
					require.NoError(t, err)
					_, err = d.Write(t.Context(), scope)
					require.ErrorIs(t, err, ErrVPNStale)
					require.Zero(t, f.driver.writes)
				} else {
					applied, err := f.q.Complete(t.Context(), scope, receipt)
					require.NoError(t, err)
					require.False(t, applied, "old terminal fact may drain but cannot acknowledge enabled state after journal ban")
					require.Equal(t, 1, f.driver.writes)
				}
				for _, identity := range []string{f.ordinary, f.bypass} {
					var raw []byte
					require.NoError(t, f.a.db.QueryRow(`SELECT desired FROM vpn_projection WHERE identity_id=$1`, identity).Scan(&raw))
					desired, err := decodeVPN(raw)
					require.NoError(t, err)
					require.False(t, desired.Native.Enabled)
					var applied int64
					require.NoError(t, f.a.db.QueryRow(`SELECT applied_generation FROM vpn_projection WHERE identity_id=$1`, identity).Scan(&applied))
					require.Zero(t, applied)
				}
			})
		}
	}
}
