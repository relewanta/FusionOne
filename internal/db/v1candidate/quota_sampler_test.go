package v1candidate

import (
	"context"
	"errors"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func sampleWorker(owner string) context.Context {
	return actor.WithContext(context.Background(), actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: "fixture-quota-sampler", AccountID: owner})
}
func sampleApproval(context.Context, QuotaCounterScope) error { return nil }
func TestQuotaSamplerSQLLimitedLagReplayAndUnlockedTransport(t *testing.T) {
	db, s, v, now := quotaObservationFixture(t)
	s.SetCounterAuthority(quotaFixtureAuthority{})
	v.Sample.Limited = true
	v.Sample.RawLifetime = 8_000_000_000
	v.Sample.PeriodCounter = 8_000_000_000
	reader := func(ctx context.Context, target QuotaReadTarget) (QuotaObservation, error) {
		// The actual account row must be available to another independent connection.
		tx, e := db.BeginTx(ctx, nil)
		if e != nil {
			return QuotaObservation{}, e
		}
		defer tx.Rollback()
		var n int
		e = tx.QueryRowContext(ctx, `SELECT 1 FROM users WHERE id=$1 FOR UPDATE NOWAIT`, target.Scope.OwnerID).Scan(&n)
		if e != nil {
			return QuotaObservation{}, e
		}
		return v, nil
	}
	sampler, err := NewQuotaSampler(s, "fixture-quota-sampler", time.Second, time.Minute, sampleApproval, reader)
	require.NoError(t, err)
	// Prove this call released its own lock without unrelated concurrent
	// account transactions making NOWAIT a nondeterministic assertion.
	_, err = sampler.Poll(sampleWorker(v.OwnerID), v.OwnerID)
	require.NoError(t, err)
	sampler, err = NewQuotaSampler(s, "fixture-quota-sampler", time.Second, time.Minute, sampleApproval, func(context.Context, QuotaReadTarget) (QuotaObservation, error) { return v, nil })
	require.NoError(t, err)
	var wg sync.WaitGroup
	errs := make(chan error, 3)
	for range 3 {
		wg.Add(1)
		go func() { defer wg.Done(); _, e := sampler.Poll(sampleWorker(v.OwnerID), v.OwnerID); errs <- e }()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		require.NoError(t, e)
	}
	var used int64
	var closed bool
	require.NoError(t, db.QueryRow(`SELECT billable_used_bytes,generation_closed FROM bypass_accounts WHERE user_id=$1`, v.OwnerID).Scan(&used, &closed))
	require.EqualValues(t, 10_000_000_000, used)
	require.False(t, closed)
	*now = now.Add(time.Second)
	v.Reference = "fixture_counter_raw_catchup"
	v.ObservedAt = *now
	v.Sample.RawLifetime = 10_000_000_000
	v.Sample.PeriodCounter = 10_000_000_000
	_, err = sampler.Poll(sampleWorker(v.OwnerID), v.OwnerID)
	require.NoError(t, err)
	require.NoError(t, db.QueryRow(`SELECT billable_used_bytes,generation_closed FROM bypass_accounts WHERE user_id=$1`, v.OwnerID).Scan(&used, &closed))
	require.EqualValues(t, 10_000_000_000, used)
	require.False(t, closed) // GET/LIMITED never closes generation
	var requests int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='quota_close_requested'`).Scan(&requests))
	require.Equal(t, 1, requests)
}
func TestQuotaSamplerSQLBudgetActorAndRotatedScopeCannotDebit(t *testing.T) {
	db, s, v, _ := quotaObservationFixture(t)
	s.SetCounterAuthority(quotaFixtureAuthority{})
	var calls atomic.Int64
	read := func(context.Context, QuotaReadTarget) (QuotaObservation, error) { calls.Add(1); return v, nil }
	deny := func(context.Context, QuotaCounterScope) error { return ErrCounterProof }
	sampler, err := NewQuotaSampler(s, "fixture-quota-sampler", time.Second, time.Minute, deny, read)
	require.NoError(t, err)
	_, err = sampler.Poll(sampleWorker(v.OwnerID), v.OwnerID)
	require.ErrorIs(t, err, ErrCounterProof)
	require.Zero(t, calls.Load())
	_, err = sampler.Poll(context.Background(), v.OwnerID)
	require.ErrorIs(t, err, actor.ErrForbidden)
	sampler, err = NewQuotaSampler(s, "fixture-quota-sampler", time.Second, time.Minute, sampleApproval, func(ctx context.Context, target QuotaReadTarget) (QuotaObservation, error) {
		_, e := db.ExecContext(ctx, `UPDATE remote_identities SET epoch=epoch+1 WHERE id=$1`, target.Scope.IdentityID)
		if e != nil {
			return QuotaObservation{}, e
		}
		out := v
		out.Sample.RawLifetime = 1_000_000_000
		out.Sample.PeriodCounter = 1_000_000_000
		return out, nil
	})
	require.NoError(t, err)
	_, err = sampler.Poll(sampleWorker(v.OwnerID), v.OwnerID)
	require.ErrorIs(t, err, ErrCounterStale)
	var used int64
	require.NoError(t, db.QueryRow(`SELECT billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, v.OwnerID).Scan(&used))
	require.Zero(t, used)
}
func TestQuotaSamplerSQLStaleErrorAndCloseFencePreserveNewGeneration(t *testing.T) {
	db, s, v, now := quotaObservationFixture(t)
	s.SetCounterAuthority(quotaFixtureAuthority{})
	stale := v
	stale.ObservedAt = now.Add(-2 * time.Minute)
	sampler, err := NewQuotaSampler(s, "fixture-quota-sampler", time.Second, time.Minute, sampleApproval, func(context.Context, QuotaReadTarget) (QuotaObservation, error) { return stale, nil })
	require.NoError(t, err)
	_, err = sampler.Poll(sampleWorker(v.OwnerID), v.OwnerID)
	require.ErrorIs(t, err, ErrCounterStale)
	sampler, err = NewQuotaSampler(s, "fixture-quota-sampler", time.Second, time.Minute, sampleApproval, func(context.Context, QuotaReadTarget) (QuotaObservation, error) {
		return QuotaObservation{}, context.DeadlineExceeded
	})
	require.NoError(t, err)
	_, err = sampler.Poll(sampleWorker(v.OwnerID), v.OwnerID)
	require.True(t, errors.Is(err, context.DeadlineExceeded))
	// Synthetic later generation only: no assertion about a real native open.
	exec(t, db, `UPDATE bypass_accounts SET quota_generation=2 WHERE user_id=$1`, v.OwnerID)
	require.ErrorIs(t, s.RequestObservedCounterClose(context.Background(), v.QuotaCounterScope), ErrCounterStale)
	var requests int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='quota_close_requested'`).Scan(&requests))
	require.Zero(t, requests)
	var used int64
	require.NoError(t, db.QueryRow(`SELECT billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, v.OwnerID).Scan(&used))
	require.Zero(t, used)
	_, err = NewQuotaSampler(s, "fixture-quota-sampler", time.Second, time.Minute, nil, func(context.Context, QuotaReadTarget) (QuotaObservation, error) { return v, nil })
	require.Error(t, err)
}
