package v1candidate

import (
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// These tests use the existing explicitly SYNTHETIC terminal authority. They
// prove durable local dispatch/recovery rules, NOT server quiescence or Native.
func dispatchFixture(t *testing.T) (queueFixture, *RestoreVPNDriver) {
	t.Helper()
	f := newQueueFixture(t, true)
	skew := time.Second
	r, err := NewRestoreSessionReader(f.a.db, &skew)
	require.NoError(t, err)
	d, err := NewRestoreVPNDriver(r, f.driver, func() time.Time { return *f.now })
	require.NoError(t, err)
	f.q.driver = d
	return f, d
}

func TestNativeDispatchSQLDurableSingleSendConcurrentReplayAndRestart(t *testing.T) {
	f, d := dispatchFixture(t)
	s, err := f.q.Claim(t.Context(), f.ordinary)
	require.NoError(t, err)
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); <-start; _, e := d.Write(t.Context(), s); results <- e }()
	}
	close(start)
	wg.Wait()
	close(results)
	winners := 0
	for e := range results {
		if e == nil {
			winners++
		} else {
			require.ErrorIs(t, e, ErrVPNStale)
		}
	}
	require.Equal(t, 1, winners)
	require.Equal(t, 1, f.driver.writes)
	var phase string
	require.NoError(t, f.a.db.QueryRow(`SELECT phase FROM vpn_write_attempts WHERE id=$1`, s.AttemptID).Scan(&phase))
	require.Equal(t, "unknown", phase, "dispatch CAS is durable even if its caller loses the response")
	// No Complete: simulate losing the response/process state. Restart over the
	// same durable rows; the new worker resolves instead of sending again.
	a, err := NewPeriodAllocator(t.Context(), f.a.db, func() time.Time { return *f.now }, nil, nil)
	require.NoError(t, err)
	_, err = NewDeviceAdmissionStore(a, deviceFixtureAuthority{})
	require.NoError(t, err)
	q, err := NewVPNQueue(t.Context(), a, f.q.policy, d)
	require.NoError(t, err)
	*f.now = f.now.Add(11 * time.Second)
	applied, err := q.RunOnce(t.Context(), f.ordinary)
	require.NoError(t, err)
	require.True(t, applied, "synthetic receipt only; not physical acceptance")
	require.Equal(t, 1, f.driver.writes)
	require.Equal(t, 1, f.driver.resolves)
}

func TestNativeDispatchSQLStaleLeaseAndChangedTargetNeverReachTransport(t *testing.T) {
	for _, change := range []string{"lease", "target", "retired", "unknown_identity"} {
		t.Run(change, func(t *testing.T) {
			f, d := dispatchFixture(t)
			s, err := f.q.Claim(t.Context(), f.ordinary)
			require.NoError(t, err)
			if change == "lease" {
				*f.now = f.now.Add(11 * time.Second)
				next, e := f.q.Claim(t.Context(), f.ordinary)
				require.NoError(t, e)
				require.True(t, next.resolution)
				require.NotEqual(t, s.LeaseToken, next.LeaseToken)
			} else if change == "retired" || change == "unknown_identity" {
				state := "retired"
				if change == "unknown_identity" {
					state = "unknown"
				}
				exec(t, f.a.db, `UPDATE remote_identities SET state=$2 WHERE id=$1`, f.ordinary, state)
			} else {
				exec(t, f.a.db, `UPDATE users SET access_state='banned',disabled_reason='fixture',revision=revision+1 WHERE id=$1`, f.c.OwnerID)
				_, err = f.a.ReadTerms(t.Context(), f.c.OwnerID)
				require.NoError(t, err)
			}
			_, err = d.Write(t.Context(), s)
			require.ErrorIs(t, err, ErrVPNStale)
			require.Zero(t, f.driver.writes)
			_, err = d.Resolve(t.Context(), s)
			require.ErrorIs(t, err, ErrVPNStale)
			require.Zero(t, f.driver.resolves)
		})
	}
}

func TestNativeDispatchSQLPersistenceFailurePreventsTransport(t *testing.T) {
	f, d := dispatchFixture(t)
	s, err := f.q.Claim(t.Context(), f.ordinary)
	require.NoError(t, err)
	exec(t, f.a.db, `CREATE FUNCTION fixture_dispatch_fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture_dispatch_failure'; END $$; CREATE TRIGGER fixture_dispatch_fault BEFORE UPDATE ON vpn_write_attempts FOR EACH ROW EXECUTE FUNCTION fixture_dispatch_fault()`)
	_, err = d.Write(t.Context(), s)
	require.Error(t, err)
	require.Zero(t, f.driver.writes)
	exec(t, f.a.db, `DROP TRIGGER fixture_dispatch_fault ON vpn_write_attempts; DROP FUNCTION fixture_dispatch_fault()`)
	_, err = d.Write(t.Context(), s)
	require.NoError(t, err)
	require.Equal(t, 1, f.driver.writes)
}

func TestNativeDispatchSQLOldEpochResolutionDrainsWithoutApplyingOldRights(t *testing.T) {
	f, d := dispatchFixture(t)
	f.driver.unknown = true
	_, err := f.q.RunOnce(t.Context(), f.ordinary)
	require.ErrorIs(t, err, ErrVPNUnknown)
	newEpoch := uuid.NewString()
	exec(t, f.a.db, `UPDATE security_recovery_state SET restore_epoch=$1,recovery_hold=true,revision=revision+1`, newEpoch)
	_, err = f.q.RunOnce(t.Context(), f.ordinary)
	require.Error(t, err)
	require.Zero(t, f.driver.resolves)
	exec(t, f.a.db, `UPDATE security_recovery_state SET recovery_hold=false`)
	*f.now = f.now.Add(11 * time.Second)
	f.driver.unknown = false
	applied, err := f.q.RunOnce(t.Context(), f.ordinary)
	require.NoError(t, err)
	require.False(t, applied, "drained old epoch may not acknowledge current restored access")
	require.Equal(t, 1, f.driver.writes)
	require.Equal(t, 1, f.driver.resolves)
	next, err := f.q.Claim(t.Context(), f.ordinary)
	require.NoError(t, err)
	require.Equal(t, newEpoch, next.RestoreEpoch)
	require.False(t, next.resolution)
	_, err = d.Resolve(t.Context(), next)
	require.ErrorIs(t, err, ErrVPNStale, "a fresh write scope is not a resolution permit")
}

func TestNativeDispatchSQLDisabledRetiredIdentityStillDispatches(t *testing.T) {
	f, d := dispatchFixture(t)
	exec(t, f.a.db, `UPDATE remote_identities SET state='retired' WHERE id=$1`, f.ordinary)
	_, err := f.a.ReadTerms(t.Context(), f.c.OwnerID)
	require.NoError(t, err)
	scope, err := f.q.Claim(t.Context(), f.ordinary)
	require.NoError(t, err)
	require.False(t, scope.Desired.Native.Enabled)
	_, err = d.Write(t.Context(), scope)
	require.NoError(t, err)
	require.Equal(t, 1, f.driver.writes, "restrictive dispatch is permitted; this is not a physical completion ACK")
	var applied int64
	require.NoError(t, f.a.db.QueryRow(`SELECT applied_generation FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&applied))
	require.Zero(t, applied)
}
