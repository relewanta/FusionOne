package v1candidate

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/traffic"
)

func TestQuotaRuntimeSQLUsageExpiryRenewalAndClosedMismatch(t *testing.T) {
	f := quotaNativeSetup(t)
	var raw int64
	reader := func(ctx context.Context, target QuotaReadTarget) (QuotaObservation, error) {
		// Network/transport boundary must run with no account lock held.
		tx, err := f.db.BeginTx(ctx, nil)
		if err != nil {
			return QuotaObservation{}, err
		}
		_, err = tx.ExecContext(ctx, `SELECT 1 FROM users WHERE id=$1 FOR UPDATE NOWAIT`, f.owner)
		tx.Rollback()
		if err != nil {
			return QuotaObservation{}, err
		}
		var active bool
		if err = f.db.QueryRowContext(ctx, `SELECT COALESCE((applied_proof->'observed'->>'enabled')::boolean,false) FROM vpn_projection WHERE identity_id=$1`, f.bypass).Scan(&active); err != nil {
			return QuotaObservation{}, err
		}
		status := "DISABLED"
		if active {
			status = "ACTIVE"
		}
		return QuotaObservation{QuotaCounterScope: target.Scope, Reference: "fixture_counter_" + uuid.NewString(), ObservedAt: *f.now, NativeStatus: status, Sample: traffic.CounterSample{IdentityEpoch: target.Scope.IdentityEpoch, Generation: target.Scope.Generation, RawLifetime: raw, PeriodCounter: raw, NativeLimit: 10_000_000_000}}, nil
	}
	w, err := NewQuotaRuntime(f.s, f.q, reader)
	require.NoError(t, err)
	require.ErrorIs(t, w.Run(t.Context()), actor.ErrForbidden)
	ctx := actor.WithContext(t.Context(), actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: QuotaRuntimeWorker})
	require.NoError(t, w.Run(ctx))
	drainQuotaFixture(t, &f)
	require.True(t, plannedQuota(t, f).Native.Enabled)
	raw = 3_000_000_000
	*f.now = f.now.Add(time.Second)
	require.NoError(t, w.Run(ctx))
	require.NoError(t, w.Run(ctx), "same counters do not bill twice")
	terms, err := f.s.a.ReadTerms(ctx, f.owner)
	require.NoError(t, err)
	*f.now = terms.Current.Period.End
	_, err = f.s.a.ReadTerms(ctx, f.owner)
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	require.NoError(t, w.Run(ctx))
	var remaining int64
	var closed bool
	require.NoError(t, f.db.QueryRow(`SELECT credited_bytes-billable_used_bytes,generation_closed FROM bypass_accounts WHERE user_id=$1`, f.owner).Scan(&remaining, &closed))
	require.EqualValues(t, 7_000_000_000, remaining)
	require.False(t, closed, "expiry must not close the accounting generation before delayed telemetry arrives")
	require.False(t, plannedQuota(t, f).Native.Enabled, "open accounting generation cannot enable an expired subscription")
	// Actual stock Panel telemetry can lag the native expiry. A late monotone
	// tail belongs to this still-open generation, including after worker restart.
	raw += 1000
	*f.now = f.now.Add(time.Second)
	require.NoError(t, w.Run(ctx))
	var generation int64
	require.NoError(t, f.db.QueryRow(`SELECT quota_generation,credited_bytes-billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, f.owner).Scan(&generation, &remaining))
	require.EqualValues(t, 1, generation)
	require.EqualValues(t, 6_999_999_000, remaining)
	// A restart cannot open an exhausted/expired subscription or guess a late tail.
	restarted, err := NewQuotaRuntime(f.s, f.q, reader)
	require.NoError(t, err)
	command := f.ordinaryCommand
	command.ID = id(2620)
	_, err = f.d.CreateOrdinary(ctx, command)
	require.NoError(t, err)
	*f.now = f.now.Add(3 * time.Second)
	paidPeriodSource(t, f.db, f.d, command, *f.now, 2621)
	_, err = f.s.a.AllocatePaid(ctx, command.ID, f.owner)
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	require.NoError(t, restarted.Run(ctx))
	drainQuotaFixture(t, &f)
	require.True(t, plannedQuota(t, f).Native.Enabled)
	require.EqualValues(t, 10_000_000_000, *plannedQuota(t, f).Native.TrafficLimitBytes)
	require.NoError(t, f.db.QueryRow(`SELECT credited_bytes-billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, f.owner).Scan(&remaining))
	require.EqualValues(t, 6_999_999_000, remaining)
	// A paid top-up closes the old accounting window before credit/reopen.
	pack, err := f.d.BypassQuote(ctx, id(90))
	require.NoError(t, err)
	cmd := BypassDraftCommand{ID: id(2900), OwnerID: f.owner, PackageID: id(90), SelectionHash: pack.Hash(), Channel: "web"}
	draft, err := f.d.CreateBypass(ctx, cmd)
	require.NoError(t, err)
	exec(t, f.db, `INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,state) VALUES($1,$2,$3,'fixture','fixture','terminal')`, id(2901), cmd.ID, f.owner)
	exec(t, f.db, `INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at,applied_at) VALUES($1,$2,$3,$4,'paid',$5,'RUB','fixture-topup','{"fixture":true}','fixture',$6,$6,$6)`, id(2902), cmd.ID, f.owner, id(2901), draft.Quote.Snapshot().AmountMinor, *f.now)
	exec(t, f.db, `UPDATE orders SET status='paid' WHERE id=$1`, cmd.ID)
	exec(t, f.db, `INSERT INTO fulfillment_jobs(order_id,user_id,paid_event_id,state,created_at,updated_at) VALUES($1,$2,$3,'pending',$4,$4)`, cmd.ID, f.owner, id(2902), *f.now)
	*f.now = f.now.Add(time.Second)
	require.NoError(t, restarted.Run(ctx))
	drainQuotaFixture(t, &f)
	require.False(t, plannedQuota(t, f).Native.Enabled)
	require.NoError(t, restarted.Run(ctx))
	require.NoError(t, restarted.Run(ctx), "closed generation waits for pending credit")
	require.NoError(t, f.db.QueryRow(`SELECT generation_closed FROM bypass_accounts WHERE user_id=$1`, f.owner).Scan(&closed))
	require.True(t, closed)
	paid, err := NewPaidApplicationWorker(f.s.a, 10, "fixture-topup")
	require.NoError(t, err)
	paid, err = paid.WithQuota(f.s)
	require.NoError(t, err)
	paidCtx := actor.WithContext(ctx, actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: "fixture-topup"})
	require.NoError(t, paid.Run(paidCtx))
	require.NoError(t, paid.Run(paidCtx))
	require.NoError(t, restarted.Run(ctx))
	drainQuotaFixture(t, &f)
	require.True(t, plannedQuota(t, f).Native.Enabled)
	require.EqualValues(t, 20_000_000_000, *plannedQuota(t, f).Native.TrafficLimitBytes)
	require.NoError(t, f.db.QueryRow(`SELECT credited_bytes-billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, f.owner).Scan(&remaining))
	require.EqualValues(t, 16_999_999_000, remaining)
	exec(t, f.db, `UPDATE security_recovery_state SET recovery_hold=TRUE`)
	require.Error(t, restarted.Run(ctx))
}

func TestQuotaRuntimeSQLCanceledReadPreservesLedger(t *testing.T) {
	f := quotaNativeSetup(t)
	w, err := NewQuotaRuntime(f.s, f.q, func(ctx context.Context, _ QuotaReadTarget) (QuotaObservation, error) {
		return QuotaObservation{}, context.DeadlineExceeded
	})
	require.NoError(t, err)
	ctx := actor.WithContext(t.Context(), actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: QuotaRuntimeWorker})
	require.True(t, errors.Is(w.Run(ctx), context.DeadlineExceeded))
	var credited, used, generation int64
	var closed bool
	require.NoError(t, f.db.QueryRow(`SELECT credited_bytes,billable_used_bytes,quota_generation,generation_closed FROM bypass_accounts WHERE user_id=$1`, f.owner).Scan(&credited, &used, &generation, &closed))
	require.EqualValues(t, 10_000_000_000, credited)
	require.Zero(t, used)
	require.Zero(t, generation)
	require.True(t, closed)
	_, err = f.s.OpenGeneration(ctx, quotaEvidence(f, 1, 0, 0, 0, 1, "open_before_read_failure"))
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	require.True(t, plannedQuota(t, f).Native.Enabled)
	require.ErrorIs(t, w.Run(ctx), context.DeadlineExceeded)
	require.False(t, plannedQuota(t, f).Native.Enabled, "unreadable active counter must queue a pause")
	require.NoError(t, f.db.QueryRow(`SELECT billable_used_bytes,generation_closed FROM bypass_accounts WHERE user_id=$1`, f.owner).Scan(&used, &closed))
	require.Zero(t, used)
	require.False(t, closed, "read failure is not final counter closure")
}

func TestQuotaRuntimeClosesAfterExplicitDisabledSourceAndNativeObservation(t *testing.T) {
	f := quotaNativeSetup(t)
	reader := func(ctx context.Context, target QuotaReadTarget) (QuotaObservation, error) {
		var enabled bool
		err := f.db.QueryRowContext(ctx, `SELECT COALESCE((applied_proof->'observed'->>'enabled')::boolean,false) FROM vpn_projection WHERE identity_id=$1`, f.bypass).Scan(&enabled)
		if err != nil {
			return QuotaObservation{}, err
		}
		status := "DISABLED"
		if enabled {
			status = "ACTIVE"
		}
		return QuotaObservation{QuotaCounterScope: target.Scope, Reference: "fixture_counter_" + uuid.NewString(), ObservedAt: *f.now, NativeStatus: status, Sample: traffic.CounterSample{IdentityEpoch: target.Scope.IdentityEpoch, Generation: target.Scope.Generation, RawLifetime: 0, PeriodCounter: 0, NativeLimit: 10_000_000_000}}, nil
	}
	w, err := NewQuotaRuntime(f.s, f.q, reader)
	require.NoError(t, err)
	ctx := actor.WithContext(t.Context(), actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: QuotaRuntimeWorker})
	require.NoError(t, w.Run(ctx))
	drainQuotaFixture(t, &f)
	require.True(t, plannedQuota(t, f).Native.Enabled)
	var eventsBefore int
	require.NoError(t, f.db.QueryRow(`SELECT count(*) FROM financial_events WHERE user_id=$1`, f.owner).Scan(&eventsBefore))
	exec(t, f.db, `UPDATE users SET access_state='disabled',disabled_reason='fixture_policy_disabled' WHERE id=$1`, f.owner)
	for _, identity := range []string{f.ordinary, f.bypass} {
		_, err = f.q.RunOnce(ctx, identity)
		require.NoError(t, err)
	}
	require.NoError(t, w.Run(ctx))
	var closed bool
	var requested int
	require.NoError(t, f.db.QueryRow(`SELECT generation_closed,(SELECT count(*) FROM admin_audit WHERE action='quota_close_requested' AND safe_diff->>'identity_id'=$2) FROM bypass_accounts WHERE user_id=$1`, f.owner, f.bypass).Scan(&closed, &requested))
	require.True(t, closed, "explicit disabled source closes only after native disabled observation")
	require.Equal(t, 1, requested)
	var grants, events int
	require.NoError(t, f.db.QueryRow(`SELECT (SELECT count(*) FROM bypass_grants WHERE user_id=$1),(SELECT count(*) FROM financial_events WHERE user_id=$1)`, f.owner).Scan(&grants, &events))
	require.Equal(t, 1, grants, "closing the usage generation does not alter its paid grant")
	require.Equal(t, eventsBefore, events, "closing the usage generation does not create a financial event")
}

func TestQuotaRuntimeSQLClosedMismatchCannotHealFromStaleRead(t *testing.T) {
	f := quotaNativeSetup(t)
	raw := int64(1)
	read := func(_ context.Context, target QuotaReadTarget) (QuotaObservation, error) {
		return QuotaObservation{QuotaCounterScope: target.Scope, Reference: "fixture_counter_mismatch", ObservedAt: *f.now, NativeStatus: "DISABLED", Sample: traffic.CounterSample{IdentityEpoch: target.Scope.IdentityEpoch, Generation: target.Scope.Generation, RawLifetime: raw, PeriodCounter: raw, NativeLimit: 1}}, nil
	}
	w, err := NewQuotaRuntime(f.s, f.q, read)
	require.NoError(t, err)
	ctx := actor.WithContext(t.Context(), actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: QuotaRuntimeWorker})
	require.ErrorIs(t, w.Run(ctx), ErrCounterStale)
	raw = 0
	require.NoError(t, w.Run(ctx), "unknown accounts are excluded, never auto-healed")
	var status string
	var generation, used int64
	require.NoError(t, f.db.QueryRow(`SELECT applied_state,quota_generation,billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, f.owner).Scan(&status, &generation, &used))
	require.Equal(t, "unknown", status)
	require.Zero(t, generation)
	require.Zero(t, used)
	require.False(t, plannedQuota(t, f).Native.Enabled)
}
