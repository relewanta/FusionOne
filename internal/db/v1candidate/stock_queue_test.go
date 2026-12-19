package v1candidate

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Synthetic stock transport tests SQL acceptance policy only, no actual VPN.
type stockQueueFixtureDriver struct {
	*queueFixtureDriver
	current           *VPNNativeTarget
	observeErr        error
	resolveCurrentErr error
}

type preflightRetryFixtureDriver struct {
	*queueFixtureDriver
	remaining map[string]int
}

func (d *preflightRetryFixtureDriver) Write(ctx context.Context, s VPNWriteScope) (VPNCompletion, error) {
	if d.remaining[s.IdentityID] > 0 {
		d.remaining[s.IdentityID]--
		return VPNCompletion{}, VPNDiagnostic("panel_read_timeout")
	}
	return d.queueFixtureDriver.Write(ctx, s)
}

func (d stockQueueFixtureDriver) Write(ctx context.Context, s VPNWriteScope) (VPNCompletion, error) {
	c, e := d.queueFixtureDriver.Write(ctx, s)
	if e != nil {
		return c, e
	}
	c.Kind = StockObservationKind
	c.StockObservedAt = c.ObservedAt
	c.TerminalAt = time.Time{}
	return c, nil
}
func (d stockQueueFixtureDriver) VerifyCompletion(s VPNWriteScope, c VPNCompletion) error {
	if c.Kind != StockObservationKind || c.Reference != "fixture_terminal_"+s.AttemptID {
		return ErrVPNTerminal
	}
	return nil
}
func (d stockQueueFixtureDriver) Resolve(context.Context, VPNWriteScope) (VPNCompletion, error) {
	return VPNCompletion{}, ErrVPNUnknown
}
func (d stockQueueFixtureDriver) ResolveCurrent(_ context.Context, s VPNWriteScope, current VPNDesired) (VPNCompletion, error) {
	if d.resolveCurrentErr != nil {
		return VPNCompletion{}, d.resolveCurrentErr
	}
	at := d.now.UTC()
	return VPNCompletion{Kind: StockObservationKind, Reference: "fixture_terminal_" + s.AttemptID, StockObservedAt: at, ObservedAt: at, ReadbackKnown: true, Observed: current.Native, RegistryRevision: current.RegistryRevision, RegistryHash: current.RegistryHash}, nil
}

func TestStockQueueOwnerObservationDistinguishesReadFailureFromPanelConflict(t *testing.T) {
	tests := []struct {
		name       string
		diagnostic VPNDiagnostic
		want       error
	}{
		{name: "temporary read failure", diagnostic: "panel_read_timeout", want: ErrVPNPanelObservationUnavailable},
		{name: "stable conflicting state", diagnostic: "native_observation_failed", want: ErrVPNStateConflict},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newQueueFixture(t, true)
			d := stockQueueFixtureDriver{queueFixtureDriver: f.driver}
			f.q.driver = d
			f.q.policy.AcceptStockObservations = true
			f.driver.unknown = true
			_, err := f.q.RunOnce(t.Context(), f.ordinary)
			require.ErrorIs(t, err, ErrVPNUnknown)

			var attempt string
			var generation int64
			require.NoError(t, f.a.db.QueryRow(`SELECT last_attempt_id,desired_generation FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&attempt, &generation))
			*f.now = f.now.Add(11 * time.Second)
			d.resolveCurrentErr = tc.diagnostic
			f.q.driver = d
			_, err = f.q.ResolveUnknownWithCurrentObservation(t.Context(), f.c.OwnerID, f.ordinary, attempt, generation)
			require.ErrorIs(t, err, tc.want)
			require.Equal(t, 1, f.driver.writes, "read-only observation never replays the old write")

			var phase, diagnostic string
			require.NoError(t, f.a.db.QueryRow(`SELECT phase,last_safe_error FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&phase, &diagnostic))
			require.Equal(t, "unknown", phase)
			require.Equal(t, string(tc.diagnostic), diagnostic)
		})
	}
}
func (d stockQueueFixtureDriver) ObserveCurrent(_ context.Context, s VPNWriteScope, current VPNDesired) (VPNCompletion, error) {
	if d.observeErr != nil {
		return VPNCompletion{}, d.observeErr
	}
	at := d.now.UTC()
	observed := current.Native
	if d.current != nil {
		observed = *d.current
	}
	return VPNCompletion{Kind: StockObservationKind, Reference: "fixture_terminal_" + s.AttemptID, StockObservedAt: at, ObservedAt: at, ReadbackKnown: true, Observed: observed, ObservedStatus: map[bool]string{true: "ACTIVE", false: "DISABLED"}[observed.Enabled], RegistryRevision: current.RegistryRevision, RegistryHash: current.RegistryHash}, nil
}

func TestStockQueueUnknownRestartUsesAcceptedStableReadbackWithoutReplayingWrite(t *testing.T) {
	f := newQueueFixture(t, true)
	f.q.driver = stockQueueFixtureDriver{queueFixtureDriver: f.driver}
	f.q.policy.AcceptStockObservations = true
	f.driver.unknown = true
	_, err := f.q.RunOnce(t.Context(), f.ordinary)
	require.ErrorIs(t, err, ErrVPNUnknown)
	require.Equal(t, 1, f.driver.writes)
	*f.now = f.now.Add(11 * time.Second)
	// Reconstructed transport over the same durable queue/attempt. The explicit
	// stock-risk policy accepts stable current readback, but never repeats PATCH.
	f.driver.unknown = false
	f.q.driver = stockQueueFixtureDriver{queueFixtureDriver: f.driver}
	_, err = f.q.RunOnce(t.Context(), f.ordinary)
	require.NoError(t, err)
	var phase, proof string
	var attempts int
	require.NoError(t, f.a.db.QueryRow(`SELECT p.phase,a.terminal_proof->>'kind' FROM vpn_projection p JOIN vpn_write_attempts a ON a.id=p.last_attempt_id WHERE p.identity_id=$1`, f.ordinary).Scan(&phase, &proof))
	require.Equal(t, "terminal", phase)
	require.Equal(t, StockObservationKind, proof)
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM vpn_write_attempts WHERE identity_id=$1`, f.ordinary).Scan(&attempts))
	require.Equal(t, 1, attempts)
	require.Equal(t, 1, f.driver.writes, "stable readback closes the local unknown without another write")
	_, err = f.q.activationBoundary(t.Context(), f.c.OwnerID, true)
	require.ErrorIs(t, err, ErrActivationProof, "ordinary observation cannot substitute for bypass/Node readiness")
}

func TestStockQueueUnknownAutomaticallyClosesOnStableCurrentReadback(t *testing.T) {
	f := newQueueFixture(t, true)
	f.q.driver = stockQueueFixtureDriver{queueFixtureDriver: f.driver}
	f.q.policy.AcceptStockObservations = true
	f.driver.unknown = true
	_, err := f.q.RunOnce(t.Context(), f.ordinary)
	require.ErrorIs(t, err, ErrVPNUnknown)
	require.Equal(t, 1, f.driver.writes)
	*f.now = f.now.Add(5 * time.Second)
	f.driver.unknown = false
	applied, err := f.q.RunOnce(t.Context(), f.ordinary)
	require.NoError(t, err)
	require.True(t, applied)
	require.Equal(t, 1, f.driver.writes, "readback recovery must not repeat the old write")
	var phase, proof string
	var terminal time.Time
	require.NoError(t, f.a.db.QueryRow(`SELECT p.phase,a.terminal_proof->>'kind',(a.terminal_proof->>'terminal_at')::timestamptz FROM vpn_projection p JOIN vpn_write_attempts a ON a.id=p.last_attempt_id WHERE p.identity_id=$1`, f.ordinary).Scan(&phase, &proof, &terminal))
	require.Equal(t, "terminal", phase)
	require.Equal(t, StockObservationKind, proof)
	require.True(t, terminal.IsZero(), "Panel readback is not terminal/quiescence proof")
	var reconciled, status string
	var safePanel []byte
	require.NoError(t, f.a.db.QueryRow(`SELECT safe_diff->>'result',safe_diff->'panel'->>'status',safe_diff->'panel' FROM admin_audit WHERE action='vpn_panel_reconciliation' AND safe_diff->>'identity_id'=$1 ORDER BY occurred_at DESC,id DESC LIMIT 1`, f.ordinary).Scan(&reconciled, &status, &safePanel))
	require.Equal(t, "target_confirmed", reconciled)
	require.Equal(t, "ACTIVE", status)
	require.NotContains(t, string(safePanel), "squads", "audit stores only the safe squad count, not Panel identities")
}

func TestStockQueueUnknownPanelReadFailureRetriesAutomaticallyWithBackoff(t *testing.T) {
	f := newQueueFixture(t, true)
	d := stockQueueFixtureDriver{queueFixtureDriver: f.driver}
	f.q.driver, f.q.policy.AcceptStockObservations = d, true
	f.driver.unknown = true
	_, err := f.q.RunOnce(t.Context(), f.ordinary)
	require.ErrorIs(t, err, ErrVPNUnknown)
	*f.now = f.now.Add(5 * time.Second)
	d.observeErr = VPNDiagnostic("panel_read_timeout")
	f.q.driver = d
	_, err = f.q.RunOnce(t.Context(), f.ordinary)
	require.ErrorIs(t, err, ErrVPNUnknown)
	var phase, code string
	var next time.Time
	require.NoError(t, f.a.db.QueryRow(`SELECT phase,last_safe_error,next_attempt_at FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&phase, &code, &next))
	require.Equal(t, "unknown", phase)
	require.Equal(t, "reconcile_panel_read_timeout", code, "read error is distinct from unknown PATCH outcome")
	require.Equal(t, 5*time.Second, next.Sub(*f.now))
	var events int
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='vpn_panel_reconciliation' AND safe_diff->>'result'='panel_unavailable'`).Scan(&events))
	require.Equal(t, 1, events)
	*f.now = f.now.Add(5 * time.Second)
	d.observeErr = nil
	f.driver.unknown = false
	f.q.driver = d
	applied, err := f.q.RunOnce(t.Context(), f.ordinary)
	require.NoError(t, err)
	require.True(t, applied)
	require.Equal(t, 1, f.driver.writes, "recovered readback does not replay the old PATCH")
}

func TestStockQueueUnknownDisableReconcilesPreservedPanelFields(t *testing.T) {
	f := newQueueFixture(t, true)
	d := stockQueueFixtureDriver{queueFixtureDriver: f.driver}
	f.q.driver, f.q.policy.AcceptStockObservations = d, true
	applied, err := f.q.RunOnce(t.Context(), f.ordinary)
	require.NoError(t, err)
	require.True(t, applied)

	var proofRaw []byte
	require.NoError(t, f.a.db.QueryRow(`SELECT applied_proof FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&proofRaw))
	var prior VPNCompletion
	require.NoError(t, json.Unmarshal(proofRaw, &prior))
	*f.now = f.now.Add(time.Second)
	_, err = f.a.db.Exec(`UPDATE users SET access_state='banned',disabled_reason='fixture',revision=revision+1 WHERE id=$1`, f.c.OwnerID)
	require.NoError(t, err)
	f.driver.unknown = true
	_, err = f.q.RunOnce(t.Context(), f.ordinary)
	require.ErrorIs(t, err, ErrVPNUnknown)

	*f.now = f.now.Add(11 * time.Second)
	prior.Observed.Enabled = false
	d.current = &prior.Observed // Panel changes status and retains groups, expiry and HWID cap.
	f.q.driver = d
	applied, err = f.q.RunOnce(t.Context(), f.ordinary)
	require.NoError(t, err)
	require.True(t, applied)
	require.Equal(t, 2, f.driver.writes, "the ambiguous disable is reconciled by reads")
}

func TestStockQueueConfirmedPreviousStateClosesOldAttemptThenAppliesLatestGeneration(t *testing.T) {
	f := newQueueFixture(t, true)
	f.q.driver = stockQueueFixtureDriver{queueFixtureDriver: f.driver}
	f.q.policy.AcceptStockObservations = true
	applied, err := f.q.RunOnce(t.Context(), f.ordinary)
	require.NoError(t, err)
	require.True(t, applied)
	var proofRaw []byte
	require.NoError(t, f.a.db.QueryRow(`SELECT applied_proof FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&proofRaw))
	var prior VPNCompletion
	require.NoError(t, json.Unmarshal(proofRaw, &prior))
	*f.now = f.now.Add(time.Second)
	_, err = f.a.db.Exec(`UPDATE users SET access_state='banned',disabled_reason='fixture',revision=revision+1 WHERE id=$1`, f.c.OwnerID)
	require.NoError(t, err)
	scope, err := f.q.Claim(t.Context(), f.ordinary)
	require.NoError(t, err)
	require.True(t, scope.Desired.Native.Enabled == false, "the latest canonical target now revokes access")
	require.NoError(t, f.q.unknown(t.Context(), scope, "native_observation_failed"))
	*f.now = f.now.Add(5 * time.Second)
	d := stockQueueFixtureDriver{queueFixtureDriver: f.driver, current: &prior.Observed}
	f.q.driver = d
	applied, err = f.q.RunOnce(t.Context(), f.ordinary)
	require.NoError(t, err)
	require.False(t, applied, "the previous active state closes the old local attempt but does not mark revocation applied")
	var generation, appliedGeneration int64
	require.NoError(t, f.a.db.QueryRow(`SELECT desired_generation,applied_generation FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&generation, &appliedGeneration))
	require.Greater(t, generation, appliedGeneration)
	*f.now = f.now.Add(f.q.policy.RetryDelay)
	d.current = nil
	applied, err = f.q.RunOnce(t.Context(), f.ordinary)
	require.NoError(t, err)
	require.True(t, applied)
	var enabled bool
	require.NoError(t, f.a.db.QueryRow(`SELECT desired_generation,applied_generation,(applied_proof->'observed'->>'enabled')::boolean FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&generation, &appliedGeneration, &enabled))
	require.Equal(t, generation, appliedGeneration)
	require.False(t, enabled, "only the latest disabled target is applied")
	require.Equal(t, 2, f.driver.writes, "readback did not replay the old PATCH; only initial and latest target were written")
}

func TestStockQueueThirdPanelValueStaysOpenAndNeverWritesBlindly(t *testing.T) {
	f := newQueueFixture(t, true)
	d := stockQueueFixtureDriver{queueFixtureDriver: f.driver}
	f.q.driver, f.q.policy.AcceptStockObservations = d, true
	f.driver.unknown = true
	_, err := f.q.RunOnce(t.Context(), f.ordinary)
	require.ErrorIs(t, err, ErrVPNUnknown)
	*f.now = f.now.Add(5 * time.Second)
	scope, err := f.q.Claim(t.Context(), f.ordinary)
	require.NoError(t, err)
	third := scope.CurrentDesired.Native
	devices := *third.Devices + 1
	third.Devices = &devices
	d.current = &third
	f.q.driver = d
	// Release this test claim through the normal worker path; restore the due row.
	_, err = f.a.db.Exec(`UPDATE vpn_projection SET lease_token=NULL,lease_until=NULL,phase='unknown',next_attempt_at=$2 WHERE identity_id=$1`, f.ordinary, *f.now)
	require.NoError(t, err)
	_, err = f.q.RunOnce(t.Context(), f.ordinary)
	require.ErrorIs(t, err, ErrVPNUnknown)
	var phase, code string
	require.NoError(t, f.a.db.QueryRow(`SELECT phase,last_safe_error FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&phase, &code))
	require.Equal(t, "unknown", phase)
	require.Equal(t, "native_panel_state_conflict", code)
	require.Equal(t, 1, f.driver.writes)
	var result string
	require.NoError(t, f.a.db.QueryRow(`SELECT safe_diff->>'result' FROM admin_audit WHERE action='vpn_panel_reconciliation' AND safe_diff->>'identity_id'=$1 ORDER BY occurred_at DESC LIMIT 1`, f.ordinary).Scan(&result))
	require.Equal(t, "state_conflict", result)
}

func TestStockQueueAmbiguousPatchOnPreviousStateIsNotAutomaticallyReplayed(t *testing.T) {
	f := newQueueFixture(t, true)
	f.q.driver = stockQueueFixtureDriver{queueFixtureDriver: f.driver}
	f.q.policy.AcceptStockObservations = true
	f.driver.unknown = true
	_, err := f.q.RunOnce(t.Context(), f.ordinary)
	require.ErrorIs(t, err, ErrVPNUnknown)
	*f.now = f.now.Add(5 * time.Second)
	d := stockQueueFixtureDriver{queueFixtureDriver: f.driver}
	// A third/previous state cannot prove that a timed-out PATCH will not arrive later.
	_, err = f.q.Claim(t.Context(), f.ordinary)
	require.NoError(t, err)
	previous := VPNNativeTarget{Enabled: false}
	d.current = &previous
	f.q.driver = d
	_, err = f.a.db.Exec(`UPDATE vpn_projection SET lease_token=NULL,lease_until=NULL,phase='unknown',next_attempt_at=$2 WHERE identity_id=$1`, f.ordinary, *f.now)
	require.NoError(t, err)
	_, err = f.q.RunOnce(t.Context(), f.ordinary)
	require.ErrorIs(t, err, ErrVPNUnknown)
	require.Equal(t, 1, f.driver.writes, "native_patch_unknown must never replay solely because Panel shows an older value")
}

func TestStockQueueSQLExplicitRiskAndReceiptSeparation(t *testing.T) {
	for _, accept := range []bool{false, true} {
		t.Run(map[bool]string{false: "default_closed", true: "owner_accepted"}[accept], func(t *testing.T) {
			f := newQueueFixture(t, true)
			f.q.driver = stockQueueFixtureDriver{queueFixtureDriver: f.driver}
			f.q.policy.AcceptStockObservations = accept
			s, err := f.q.Claim(t.Context(), f.ordinary)
			require.NoError(t, err)
			c, err := f.q.driver.Write(t.Context(), s)
			require.NoError(t, err)
			applied, err := f.q.Complete(t.Context(), s, c)
			if !accept {
				require.ErrorIs(t, err, ErrVPNTerminal)
				require.False(t, applied)
				return
			}
			require.NoError(t, err)
			require.True(t, applied)
			var kind string
			var terminal time.Time
			require.NoError(t, f.a.db.QueryRow(`SELECT terminal_proof->>'kind',(terminal_proof->>'terminal_at')::timestamptz FROM vpn_write_attempts WHERE id=$1`, s.AttemptID).Scan(&kind, &terminal))
			require.Equal(t, StockObservationKind, kind)
			require.True(t, terminal.IsZero())
			_, err = f.q.RunOnce(t.Context(), f.bypass)
			require.NoError(t, err)
			_, err = f.q.ActivateIfReady(t.Context(), f.c.OwnerID)
			require.NoError(t, err)
			_, err = f.q.activationBoundary(t.Context(), f.c.OwnerID, true)
			require.NoError(t, err)
			f.q.policy.AcceptStockObservations = false
			_, err = f.q.activationBoundary(t.Context(), f.c.OwnerID, true)
			require.ErrorIs(t, err, ErrActivationProof)
		})
	}
}

func TestStockQueueOwnerCurrentObservationClosesUnknownWithoutReplay(t *testing.T) {
	f := newQueueFixture(t, true)
	f.q.driver = stockQueueFixtureDriver{queueFixtureDriver: f.driver}
	f.q.policy.AcceptStockObservations = true
	f.driver.unknown = true
	_, err := f.q.RunOnce(t.Context(), f.ordinary)
	require.ErrorIs(t, err, ErrVPNUnknown)
	var attempt string
	var generation int64
	require.NoError(t, f.a.db.QueryRow(`SELECT last_attempt_id,desired_generation FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&attempt, &generation))
	*f.now = f.now.Add(11 * time.Second)
	out, err := f.q.ResolveUnknownWithCurrentObservation(t.Context(), f.c.OwnerID, f.ordinary, attempt, generation)
	require.NoError(t, err)
	require.Equal(t, StockObservationKind, out.ProofKind)
	require.False(t, out.QuiescenceProven)
	require.Equal(t, generation, out.Desired)
	require.Equal(t, generation, out.Applied)
	require.Equal(t, 1, f.driver.writes, "owner resolution must never replay the old write")
	var phase, proof string
	require.NoError(t, f.a.db.QueryRow(`SELECT p.phase,a.terminal_proof->>'kind' FROM vpn_projection p JOIN vpn_write_attempts a ON a.id=p.last_attempt_id WHERE p.identity_id=$1`, f.ordinary).Scan(&phase, &proof))
	require.Equal(t, "terminal", phase)
	require.Equal(t, StockObservationKind, proof)
}

func TestStockQueuePanelPreflightFailureRetriesOrdinaryAndBypassWithoutUnknown(t *testing.T) {
	f := newQueueFixture(t, true)
	d := &preflightRetryFixtureDriver{queueFixtureDriver: f.driver, remaining: map[string]int{f.ordinary: 1, f.bypass: 1}}
	f.q.driver = d
	for _, identity := range []string{f.ordinary, f.bypass} {
		_, err := f.q.RunOnce(t.Context(), identity)
		require.ErrorIs(t, err, ErrVPNPreflightNotDispatched)
		var phase, diagnostic, proofKind string
		var next time.Time
		var desired, applied int64
		require.NoError(t, f.a.db.QueryRow(`SELECT p.phase,p.last_safe_error,p.next_attempt_at,p.desired_generation,p.applied_generation,a.terminal_proof->>'kind' FROM vpn_projection p JOIN vpn_write_attempts a ON a.id=p.last_attempt_id WHERE p.identity_id=$1`, identity).Scan(&phase, &diagnostic, &next, &desired, &applied, &proofKind))
		require.Equal(t, "terminal", phase, "a verified preflight failure is not a remote unknown")
		require.Equal(t, "panel_read_timeout", diagnostic)
		require.Equal(t, preflightNoDispatchProof, proofKind)
		require.Greater(t, desired, applied)
		require.Equal(t, 5*time.Second, next.Sub(*f.now))
	}
	require.Zero(t, f.driver.writes, "failed preflights must not reach a modifying driver call")
	*f.now = f.now.Add(5 * time.Second)
	for _, identity := range []string{f.ordinary, f.bypass} {
		applied, err := f.q.RunOnce(t.Context(), identity)
		require.NoError(t, err)
		require.True(t, applied, "recovered Panel preflight should continue normal projection delivery")
		var phase, errorCode string
		var desired, generation int64
		require.NoError(t, f.a.db.QueryRow(`SELECT phase,last_safe_error,desired_generation,applied_generation FROM vpn_projection WHERE identity_id=$1`, identity).Scan(&phase, &errorCode, &desired, &generation))
		require.Equal(t, "terminal", phase)
		require.NotContains(t, errorCode, "panel_read_")
		require.NotContains(t, errorCode, "native_panel_preflight")
		require.NotEqual(t, "remote_outcome_unknown", errorCode)
		require.LessOrEqual(t, generation, desired)
	}
	require.Equal(t, 2, f.driver.writes)
}

func TestStockQueuePreviouslyRecordedPreflightUnknownIsSafelyRetried(t *testing.T) {
	f := newQueueFixture(t, true)
	s, err := f.q.Claim(t.Context(), f.ordinary)
	require.NoError(t, err)
	require.NoError(t, f.q.unknown(t.Context(), s, "native_panel_preflight_failed"))
	*f.now = f.now.Add(11 * time.Second)
	_, err = f.q.RunOnce(t.Context(), f.ordinary)
	require.ErrorIs(t, err, ErrVPNBusy, "legacy preflight diagnostic closes only the old local attempt first")
	require.Zero(t, f.driver.writes)
	var phase, kind string
	require.NoError(t, f.a.db.QueryRow(`SELECT p.phase,a.terminal_proof->>'kind' FROM vpn_projection p JOIN vpn_write_attempts a ON a.id=p.last_attempt_id WHERE p.identity_id=$1`, f.ordinary).Scan(&phase, &kind))
	require.Equal(t, "terminal", phase)
	require.Equal(t, preflightNoDispatchProof, kind)
	*f.now = f.now.Add(5 * time.Second)
	applied, err := f.q.RunOnce(t.Context(), f.ordinary)
	require.NoError(t, err)
	require.True(t, applied)
	require.Equal(t, 1, f.driver.writes, "only the new request after successful fresh preflight is dispatched")
	var count int
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM vpn_write_attempts WHERE identity_id=$1`, f.ordinary).Scan(&count))
	require.Equal(t, 2, count)
}

func TestStockQueuePanelPreflightRetriesHaveBoundedBackoff(t *testing.T) {
	f := newQueueFixture(t, true)
	d := &preflightRetryFixtureDriver{queueFixtureDriver: f.driver, remaining: map[string]int{f.ordinary: 5}}
	f.q.driver = d
	backoff := []time.Duration{5 * time.Second, 25 * time.Second, 125 * time.Second, 625 * time.Second, 24 * time.Hour}
	for i, delay := range backoff {
		_, err := f.q.RunOnce(t.Context(), f.ordinary)
		require.ErrorIs(t, err, ErrVPNPreflightNotDispatched)
		var code string
		var next time.Time
		require.NoError(t, f.a.db.QueryRow(`SELECT last_safe_error,next_attempt_at FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&code, &next))
		require.Equal(t, delay, next.Sub(*f.now), "backoff must grow and stop automatic bursts after five attempts")
		if i == 4 {
			require.Equal(t, "native_panel_preflight_retries_exhausted", code)
		} else {
			require.Equal(t, "panel_read_timeout", code)
		}
		if i < len(backoff)-1 {
			*f.now = f.now.Add(delay)
		}
	}
	require.Zero(t, f.driver.writes)
}
