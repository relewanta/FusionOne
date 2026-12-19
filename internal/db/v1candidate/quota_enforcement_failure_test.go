package v1candidate

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/traffic"
)

// Deterministic error-path proof, separate from the retained real VLESS run.
// An ACTIVE Panel status cannot postpone a pause once its counter is exhausted.
func TestQuotaRuntimeSQLExhaustionQueuesImmediatelyAndFailedDisableIsNotApplied(t *testing.T) {
	f := quotaNativeSetup(t)
	_, err := f.s.OpenGeneration(t.Context(), quotaEvidence(f, 1, 0, 0, 0, 0, "failure_check_open"))
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	require.True(t, plannedQuota(t, f).Native.Enabled)
	var appliedBefore int64
	require.NoError(t, f.db.QueryRow(`SELECT applied_generation FROM vpn_projection WHERE identity_id=$1`, f.bypass).Scan(&appliedBefore))
	const overrun = int64(34_683_184)
	const raw = int64(10_000_000_000) + overrun
	w, err := NewQuotaRuntime(f.s, f.q, func(_ context.Context, target QuotaReadTarget) (QuotaObservation, error) {
		return QuotaObservation{QuotaCounterScope: target.Scope, Reference: "fixture_counter_active_exhausted", ObservedAt: *f.now, NativeStatus: "ACTIVE", Sample: traffic.CounterSample{IdentityEpoch: target.Scope.IdentityEpoch, Generation: target.Scope.Generation, RawLifetime: raw, PeriodCounter: raw, NativeLimit: 10_000_000_000}}, nil
	})
	require.NoError(t, err)
	ctx := actor.WithContext(t.Context(), actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: QuotaRuntimeWorker})
	require.NoError(t, w.Run(ctx))
	require.False(t, plannedQuota(t, f).Native.Enabled, "same tick must enqueue restriction without waiting for Panel LIMITED")
	require.NoError(t, w.Run(ctx), "repeated observed tail must not double count")
	f.driver.unknown = true
	_, err = f.q.RunOnce(ctx, f.bypass)
	require.ErrorIs(t, err, ErrVPNUnknown)
	var desired, applied, used, storedOverrun int64
	var phase string
	require.NoError(t, f.db.QueryRow(`SELECT p.desired_generation,p.applied_generation,p.phase,a.billable_used_bytes,a.overrun_bytes FROM vpn_projection p JOIN bypass_accounts a ON a.remote_identity=p.identity_id WHERE p.identity_id=$1`, f.bypass).Scan(&desired, &applied, &phase, &used, &storedOverrun))
	require.Greater(t, desired, applied)
	require.Equal(t, appliedBefore, applied, "failed restriction cannot be marked applied")
	require.Equal(t, "unknown", phase)
	require.EqualValues(t, 10_000_000_000, used)
	require.Equal(t, overrun, storedOverrun)
}
