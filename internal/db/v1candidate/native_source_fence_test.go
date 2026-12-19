package v1candidate

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNativeDispatchSQLRestrictiveSourceBeforeProjectionRefresh(t *testing.T) {
	for _, change := range []string{"pending_ban", "confirmed_ban", "disabled", "revision"} {
		t.Run(change, func(t *testing.T) {
			f, d := dispatchFixture(t)
			scope, err := f.q.Claim(t.Context(), f.ordinary)
			require.NoError(t, err)
			require.True(t, scope.Desired.Native.Enabled)
			switch change {
			case "pending_ban":
				insertDeviceBan(t, f, "pending")
			case "confirmed_ban":
				insertDeviceBan(t, f, "confirmed")
			case "disabled":
				exec(t, f.a.db, `UPDATE users SET access_state='disabled',disabled_reason='fixture' WHERE id=$1`, f.c.OwnerID)
			case "revision":
				exec(t, f.a.db, `UPDATE users SET revision=revision+1 WHERE id=$1`, f.c.OwnerID)
			}
			// Deliberately no ReadTerms/refresh/worker tick between source change and RPC.
			var generation int64
			var enabled bool
			require.NoError(t, f.a.db.QueryRow(`SELECT desired_generation,(desired->'native'->>'enabled')::boolean FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&generation, &enabled))
			require.Equal(t, scope.Generation, generation)
			require.True(t, enabled)
			_, err = d.Write(t.Context(), scope)
			require.ErrorIs(t, err, ErrVPNStale)
			require.Zero(t, f.driver.writes)
			var phase string
			require.NoError(t, f.a.db.QueryRow(`SELECT phase FROM vpn_write_attempts WHERE id=$1`, scope.AttemptID).Scan(&phase))
			require.Equal(t, "inflight", phase, "rejected CAS never authorizes a send")
		})
	}
}

func TestNativeDispatchSQLExpiryAtActualCallbackBoundary(t *testing.T) {
	for _, delta := range []time.Duration{-time.Microsecond, 0, time.Microsecond} {
		t.Run(delta.String(), func(t *testing.T) {
			f, d := dispatchFixture(t)
			scope, err := f.q.Claim(t.Context(), f.ordinary)
			require.NoError(t, err)
			end := *scope.Desired.Native.Expiry
			// Keep lease valid beyond expiry to isolate the native expiry guard itself.
			exec(t, f.a.db, `UPDATE vpn_projection SET lease_until=$2 WHERE identity_id=$1`, f.ordinary, end.Add(time.Minute))
			*f.now = end.Add(delta)
			_, err = d.Write(t.Context(), scope)
			if delta < 0 {
				require.NoError(t, err)
				require.Equal(t, 1, f.driver.writes)
			} else {
				require.ErrorIs(t, err, ErrVPNStale)
				require.Zero(t, f.driver.writes)
			}
		})
	}
}

func TestNativeDispatchSQLRestrictiveDisabledTargetStillAllowedAfterBan(t *testing.T) {
	f, d := dispatchFixture(t)
	exec(t, f.a.db, `UPDATE users SET access_state='disabled',disabled_reason='fixture',revision=revision+1 WHERE id=$1`, f.c.OwnerID)
	scope, err := f.q.Claim(t.Context(), f.ordinary)
	require.NoError(t, err)
	require.False(t, scope.Desired.Native.Enabled)
	insertDeviceBan(t, f, "pending")
	exec(t, f.a.db, `UPDATE users SET revision=revision+1 WHERE id=$1`, f.c.OwnerID)
	_, err = d.Write(t.Context(), scope)
	require.NoError(t, err)
	require.Equal(t, 1, f.driver.writes, "source restrictions must not suppress a disable")
}
