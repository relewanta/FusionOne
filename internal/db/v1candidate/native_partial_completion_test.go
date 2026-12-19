package v1candidate

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Synthetic terminal facts do not establish Panel/Node quiescence. This verifies
// exact local readback matching, not native causal isolation or a remote deadline.
func TestVPNQueueSQLPartialOrdinaryReadbackNeverAcknowledgesApplied(t *testing.T) {
	for _, variant := range []string{"unexpected_quota", "unexpected_reset"} {
		t.Run(variant, func(t *testing.T) {
			f := newQueueFixture(t, true)
			scope, err := f.q.Claim(t.Context(), f.ordinary)
			require.NoError(t, err)
			require.True(t, scope.Desired.Native.Enabled)
			require.Nil(t, scope.Desired.Native.TrafficLimitBytes)
			receipt := f.driver.receipt(scope)
			if variant == "unexpected_quota" {
				quota := int64(123)
				receipt.Observed.TrafficLimitBytes = &quota
				receipt.Observed.TrafficStrategy = "NO_RESET"
			} else {
				receipt.Observed.TrafficStrategy = "MONTHLY"
			}
			applied, err := f.q.Complete(t.Context(), scope, receipt)
			require.NoError(t, err)
			require.False(t, applied)
			var generation int64
			var phase, safeError string
			require.NoError(t, f.a.db.QueryRow(`SELECT applied_generation,phase,last_safe_error FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&generation, &phase, &safeError))
			require.Zero(t, generation)
			require.Equal(t, "terminal", phase)
			require.Equal(t, "native_target_not_observed", safeError)
			var attemptPhase string
			require.NoError(t, f.a.db.QueryRow(`SELECT phase FROM vpn_write_attempts WHERE id=$1`, scope.AttemptID).Scan(&attemptPhase))
			require.Equal(t, "terminal", attemptPhase, "verified terminal fact may drain without target acknowledgement")
			*f.now = f.now.Add(f.q.policy.RetryDelay)
			next, err := f.q.Claim(t.Context(), f.ordinary)
			require.NoError(t, err)
			require.False(t, next.resolution)
			require.NotEqual(t, scope.AttemptID, next.AttemptID)
			applied, err = f.q.Complete(t.Context(), next, f.driver.receipt(next))
			require.NoError(t, err)
			require.True(t, applied, "exact subsequent readback can acknowledge current target")
		})
	}
}
