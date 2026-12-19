package v1candidate

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// Local request-path fixture only; never claims real native or physical proof.
type subscriptionFeedFixtureAuthority struct{ deviceFixtureAuthority }

func (a subscriptionFeedFixtureAuthority) VerifyDeviceRequest(ctx context.Context, s DeviceEnforcementScope, r DeviceAdmissionRequest) error {
	if r.Reference != "r1_subscription_hwid" || r.OwnerID != s.OwnerID || r.RestoreEpoch != s.RestoreEpoch {
		return ErrDeviceAdmission
	}
	r.Reference = "fixture_authenticated_device"
	return a.deviceFixtureAuthority.VerifyDeviceRequest(ctx, s, r)
}

func feedAdmissionFixture(t *testing.T) queueFixture {
	t.Helper()
	f := newQueueFixtureDevices(t, true, 3)
	f.a.devices.authority = subscriptionFeedFixtureAuthority{}
	for _, identity := range []string{f.ordinary, f.bypass} {
		_, err := f.q.RunOnce(t.Context(), identity)
		require.NoError(t, err)
	}
	return f
}

func TestVPNFeedAdmissionSQLSharedThreePlacesRaceReplayAndBothOrigins(t *testing.T) {
	f := feedAdmissionFixture(t)
	writes := f.driver.writes
	for _, hash := range []string{strings.Repeat("a", 64), strings.Repeat("b", 64)} {
		require.NoError(t, f.q.AdmitFeedHWID(t.Context(), f.c.OwnerID, hash))
		require.NoError(t, f.q.AdmitFeedHWID(t.Context(), f.c.OwnerID, hash))
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, hash := range []string{strings.Repeat("c", 64), strings.Repeat("d", 64)} {
		wg.Add(1)
		go func(hash string) {
			defer wg.Done()
			<-start
			results <- f.q.AdmitFeedHWID(t.Context(), f.c.OwnerID, hash)
		}(hash)
	}
	close(start)
	wg.Wait()
	close(results)
	winners := 0
	for err := range results {
		if err == nil {
			winners++
		} else {
			require.True(t, errors.Is(err, ErrDeviceCapacity) || errors.Is(err, ErrDeviceRegistry))
		}
	}
	require.Equal(t, 1, winners)
	var registered, origins int
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM registered_devices WHERE user_id=$1 AND state='registered'`, f.c.OwnerID).Scan(&registered))
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='device_registered_via' AND safe_diff->>'owner_id'=$1`, f.c.OwnerID).Scan(&origins))
	require.Equal(t, 3, registered)
	require.Equal(t, 6, origins, "ordinary+bypass audit bindings share one device slot each")
	require.Equal(t, writes, f.driver.writes, "registration is not native dispatch or ACK")
	_, err := f.q.FeedSnapshotForHWID(t.Context(), f.c.OwnerID, strings.Repeat("a", 64))
	require.ErrorIs(t, err, ErrActivationProof, "local admission does not bypass new registry projection work")
}

func TestVPNFeedAdmissionSQLKeepsAuthoritiesHoldIdentityAndRevocationFences(t *testing.T) {
	for _, change := range []string{"authority", "hold", "missing_bypass", "revoked_hwid", "expiry"} {
		t.Run(change, func(t *testing.T) {
			f := feedAdmissionFixture(t)
			hash := strings.Repeat("a", 64)
			switch change {
			case "authority":
				f.a.devices.authority = deviceFixtureAuthority{}
			case "hold":
				exec(t, f.a.db, `UPDATE security_recovery_state SET recovery_hold=true,revision=revision+1 WHERE singleton`)
			case "expiry":
				terms, err := f.a.ReadTerms(t.Context(), f.c.OwnerID)
				require.NoError(t, err)
				*f.now = *terms.Expiry
			case "missing_bypass":
				exec(t, f.a.db, `UPDATE remote_identities SET state='retired' WHERE id=$1`, f.bypass)
			case "revoked_hwid":
				require.NoError(t, f.q.AdmitFeedHWID(t.Context(), f.c.OwnerID, hash))
				exec(t, f.a.db, `UPDATE registered_devices SET state='revoked',revision=revision+1 WHERE user_id=$1 AND hwid_hash=$2`, f.c.OwnerID, hash)
			}
			require.Error(t, f.q.AdmitFeedHWID(t.Context(), f.c.OwnerID, hash))
			var registered int
			require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM registered_devices WHERE user_id=$1 AND state='registered'`, f.c.OwnerID).Scan(&registered))
			require.Zero(t, registered)
			if change == "hold" || change == "expiry" {
				for _, identity := range []string{f.ordinary, f.bypass} {
					var raw []byte
					require.NoError(t, f.a.db.QueryRow(`SELECT desired FROM vpn_projection WHERE identity_id=$1`, identity).Scan(&raw))
					target, err := decodeVPN(raw)
					require.NoError(t, err)
					require.False(t, target.Native.Enabled, "denial must persist the restrictive targets for workers")
				}
			}
		})
	}
}
