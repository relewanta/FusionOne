package v1candidate

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type historyFixtureAuthority struct{ quotaFixtureAuthority }

func (a historyFixtureAuthority) VerifyCounter(s QuotaCounterScope, v QuotaObservation, action string) error {
	if action == "historical" {
		action = "sample"
	}
	return a.quotaFixtureAuthority.VerifyCounter(s, v, action)
}
func TestQuotaAcceptanceLimits(t *testing.T) {
	for _, v := range []struct{ quota, want int64 }{{1, 0}, {101, 1}, {1_000_000_000, 10_000_000}, {10_000_000_000, 100_000_000}, {20_000_000_000, 100_000_000}} {
		got, err := QuotaOvershootLimit(v.quota)
		require.NoError(t, err)
		require.Equal(t, v.want, got)
	}
	_, err := QuotaOvershootLimit(0)
	require.Error(t, err)
	require.Equal(t, 10*time.Second, QuotaPollTarget)
	require.Equal(t, 60*time.Second, QuotaDisconnectDeadline)
}
func TestQuotaHistorySQLNoOverrunDebtLateReplayAndContradiction(t *testing.T) {
	f := quotaNativeSetup(t)
	ctx := context.Background()
	f.s.SetCounterAuthority(historyFixtureAuthority{})
	_, err := f.s.OpenGeneration(ctx, quotaEvidence(f, 1, 0, 0, 0, 0, "history_open"))
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	final := quotaEvidence(f, 1, 1, 10_050_000_000, 10_050_000_000, 10_000_000_000, "history_final")
	_, err = f.s.ObserveCounter(ctx, final, false)
	require.NoError(t, err)
	require.NoError(t, f.s.RequestCounterClose(ctx, f.owner))
	drainQuotaFixture(t, &f)
	final.ObservedAt = *f.now
	_, err = f.s.ObserveCounter(ctx, final, true)
	require.ErrorIs(t, err, ErrCounterStale, "reference cannot change kind")
	final.Reference = "fixture_counter_history_closed"
	closed, err := f.s.ObserveCounter(ctx, final, true)
	require.NoError(t, err)
	require.EqualValues(t, 50_000_000, closed.Overrun)
	quote, err := f.d.BypassQuote(ctx, id(90))
	require.NoError(t, err)
	command := BypassDraftCommand{ID: id(2760), OwnerID: f.owner, PackageID: id(90), SelectionHash: quote.Hash(), Channel: "web"}
	draft, err := f.d.CreateBypass(ctx, command)
	require.NoError(t, err)
	*f.now = f.now.Add(3 * time.Second)
	exec(t, f.db, `INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,external_tx,state,provider_status) VALUES($1,$2,$3,'fixture','fixture',$4,'terminal','CONFIRMED')`, id(2761), command.ID, f.owner, id(2761))
	exec(t, f.db, `INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at,applied_at) VALUES($1,$2,$3,$4,'paid',$5,'RUB','fixture-history-paid','{"synthetic":true}','fixture',$6,$6,$6)`, id(2762), command.ID, f.owner, id(2761), draft.Quote.Snapshot().AmountMinor, *f.now)
	exec(t, f.db, `UPDATE orders SET status='paid' WHERE id=$1`, command.ID)
	exec(t, f.db, `INSERT INTO fulfillment_jobs VALUES($1,$2,$3,'pending',NULL,NULL,$4,$4)`, command.ID, f.owner, id(2762), *f.now)
	late := final
	late.Reference = "fixture_counter_history_delayed"
	late.Sample.RawLifetime = 10_025_000_000
	late.Sample.PeriodCounter = 10_025_000_000
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 4; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); _, e := f.s.GrantPaid(ctx, command.ID, f.owner); errs <- e }()
		go func() { defer wg.Done(); _, e := f.s.ObserveCounter(ctx, late, false); errs <- e }()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		require.NoError(t, e)
	}
	opened, err := f.s.OpenGeneration(ctx, quotaEvidence(f, 1, 1, 10_050_000_000, 10_050_000_000, 10_000_000_000, "history_new_open"))
	require.NoError(t, err)
	remaining, err := opened.Remaining()
	require.NoError(t, err)
	require.EqualValues(t, 10_000_000_000, remaining)
	drainQuotaFixture(t, &f)
	require.EqualValues(t, 20_050_000_000, *plannedQuota(t, f).Native.TrafficLimitBytes)
	// New store object simulates collector restart; immutable SQL state is authority.
	restarted := *f.s
	restarted.SetCounterAuthority(historyFixtureAuthority{})
	_, err = restarted.ObserveCounter(ctx, late, false)
	require.NoError(t, err)
	var count int
	var used int64
	require.NoError(t, f.db.QueryRow(`SELECT count(*) FROM quota_late_observations`).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, f.db.QueryRow(`SELECT allocated_used_bytes FROM bypass_grants WHERE source_order=$1`, command.ID).Scan(&used))
	require.Zero(t, used)
	var overrun int64
	require.NoError(t, f.db.QueryRow(`SELECT (snapshot->>'Overrun')::bigint FROM quota_generation_history WHERE kind='closed' AND quota_generation=1`).Scan(&overrun))
	require.EqualValues(t, 50_000_000, overrun)
	current := quotaEvidence(f, 1, 2, 10_075_000_000, 10_075_000_000, 20_050_000_000, "history_new_usage")
	next, err := restarted.ObserveCounter(ctx, current, false)
	require.NoError(t, err)
	remaining, err = next.Remaining()
	require.NoError(t, err)
	require.EqualValues(t, 9_975_000_000, remaining)
	// An alleged old sample beyond the sealed final boundary is preserved but
	// cannot be charged to a new pack. No guessed correction of immutable lots.
	bad := late
	bad.Reference = "fixture_counter_history_contradiction"
	bad.Sample.RawLifetime = 10_060_000_000
	_, err = restarted.ObserveCounter(ctx, bad, false)
	require.ErrorIs(t, err, ErrQuotaBarrier)
	var status string
	require.NoError(t, f.db.QueryRow(`SELECT applied_state FROM bypass_accounts WHERE user_id=$1`, f.owner).Scan(&status))
	require.Equal(t, "unknown", status)
	current.Reference = "fixture_counter_after_dispute"
	current.Sample.RawLifetime++
	_, err = restarted.ObserveCounter(ctx, current, false)
	require.ErrorIs(t, err, ErrQuotaBarrier)
	require.NoError(t, f.db.QueryRow(`SELECT allocated_used_bytes FROM bypass_grants WHERE source_order=$1`, command.ID).Scan(&used))
	require.EqualValues(t, 25_000_000, used)
	_, err = f.db.Exec(`UPDATE quota_generation_history SET snapshot='{}'`)
	require.Error(t, err)
	_, err = f.db.Exec(`DELETE FROM quota_late_observations`)
	require.Error(t, err)
}
