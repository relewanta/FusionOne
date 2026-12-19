package v1candidate

import (
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Existing synthetic native/HWID authorities exercise the local boundary only.
// This test cannot prove that physical Panel/Node paths call CheckAccess.
func accessFixture(t *testing.T) (quotaNativeFixture, DeviceAdmissionRequest, RegisteredSlot) {
	t.Helper()
	f := quotaNativeSetup(t)
	_, err := f.s.OpenGeneration(t.Context(), quotaEvidence(f, 1, 0, 0, 0, 0, "access-open"))
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	r := DeviceAdmissionRequest{OwnerID: f.owner, IdentityID: f.ordinary, IdentityEpoch: 1, RestoreEpoch: f.epoch, HWIDHash: strings.Repeat("a", 64), Reference: "fixture_authenticated_device"}
	entry, err := f.s.a.devices.Admit(t.Context(), r)
	require.NoError(t, err)
	r.ExpectedRegistryRevision = entry.Revision
	return f, r, entry
}

func TestDeviceAccessSQLBothPathsRequireWholeRegistryAndCurrentRequest(t *testing.T) {
	f, r, _ := accessFixture(t)
	s := f.s.a.devices
	require.ErrorIs(t, s.CheckAccess(t.Context(), r), ErrDeviceAdmission, "registration is pending, not applied access")
	_, err := f.q.RunOnce(t.Context(), f.ordinary)
	require.NoError(t, err)
	require.ErrorIs(t, s.CheckAccess(t.Context(), r), ErrDeviceAdmission, "one path cannot stand in for both")
	drainQuotaFixture(t, &f)
	var wg sync.WaitGroup
	errors := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			request := r
			if i%2 == 1 {
				request.IdentityID = f.bypass
			}
			errors <- s.CheckAccess(t.Context(), request)
		}(i)
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		require.NoError(t, err)
	}
	var count int
	require.NoError(t, f.db.QueryRow(`SELECT count(*) FROM registered_devices WHERE user_id=$1`, f.owner).Scan(&count))
	require.Equal(t, 1, count, "ordinary and bypass share the same registered device")
	bad := r
	bad.ExpectedRegistryRevision--
	require.ErrorIs(t, s.CheckAccess(t.Context(), bad), ErrDeviceRegistry)
	bad = r
	bad.IdentityEpoch++
	require.ErrorIs(t, s.CheckAccess(t.Context(), bad), ErrDeviceAdmission)
	bad = r
	bad.HWIDHash = strings.Repeat("b", 64)
	require.ErrorIs(t, s.CheckAccess(t.Context(), bad), ErrDeviceRegistry)
	bad = r
	bad.Reference = "client_assertion_only"
	require.ErrorIs(t, s.CheckAccess(t.Context(), bad), ErrDeviceAdmission)
	bad = r
	bad.RestoreEpoch = uuid.NewString()
	require.ErrorIs(t, s.CheckAccess(t.Context(), bad), ErrDeviceRegistry)
}

func TestDeviceAccessSQLRevocationBanHoldExpiryAndDisabledBypass(t *testing.T) {
	t.Run("revocation", func(t *testing.T) {
		f, r, entry := accessFixture(t)
		drainQuotaFixture(t, &f)
		s := f.s.a.devices
		require.NoError(t, s.CheckAccess(t.Context(), r))
		_, err := s.Unbind(t.Context(), DeviceUnbindCommand{ID: uuid.NewString(), OwnerID: f.owner, DeviceID: entry.ID, ExpectedRevision: entry.Revision})
		require.NoError(t, err)
		r.ExpectedRegistryRevision++
		for _, identity := range []string{f.ordinary, f.bypass} {
			r.IdentityID = identity
			require.ErrorIs(t, s.CheckAccess(t.Context(), r), ErrDeviceRegistry)
		}
	})
	for _, change := range []string{"ban", "hold", "expiry", "disabled_bypass"} {
		t.Run(change, func(t *testing.T) {
			f, r, _ := accessFixture(t)
			drainQuotaFixture(t, &f)
			s := f.s.a.devices
			require.NoError(t, s.CheckAccess(t.Context(), r))
			switch change {
			case "ban":
				exec(t, f.db, `INSERT INTO security_restrictions(operation_id,subject_kind,subject_id,revision,kind,payload_hash,restore_epoch,protection_state) VALUES($1,'user',$2,1,'ban',$3,$4,'confirmed')`, uuid.NewString(), f.owner, strings.Repeat("b", 64), f.epoch)
			case "hold":
				exec(t, f.db, `UPDATE security_recovery_state SET recovery_hold=true`)
			case "expiry":
				v, err := f.s.a.ReadTerms(t.Context(), f.owner)
				require.NoError(t, err)
				*f.now = v.Current.Period.End
			case "disabled_bypass":
				_, err := f.s.ObserveCounter(t.Context(), quotaEvidence(f, 1, 1, 10_000_000_000, 10_000_000_000, 10_000_000_000, "access-exhausted"), false)
				require.NoError(t, err)
				drainQuotaFixture(t, &f)
			}
			if change == "disabled_bypass" {
				r.IdentityID = f.bypass
			}
			require.Error(t, s.CheckAccess(t.Context(), r))
			if change == "expiry" {
				var enabled bool
				require.NoError(t, f.db.QueryRow(`SELECT desired->'native'->>'enabled'='true' FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&enabled))
				require.False(t, enabled, "a denial commits the refreshed disable target")
			}
		})
	}
}
