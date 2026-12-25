package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/recovery"
)

func paymentPollFixturePolicy() PaymentReconcilePolicy {
	return PaymentReconcilePolicy{Batch: 73, Concurrency: 2, RPS: 1000, RunBudget: 20 * time.Second, RequestTimeout: time.Second, Interval: time.Minute, MaxAge: time.Hour, Grace: time.Minute}
}
func paymentPollFixtureClock(p *PaymentReconciler, now *time.Time) {
	p.clock = func(context.Context, *sql.Tx) (time.Time, error) { return *now, nil }
}
func pendingPollFixture(t *testing.T) (*sql.DB, *AttemptJournal, AttemptCommand, *time.Time) {
	t.Helper()
	db, _, j, c, now := attemptFixtureSQL(t)
	ctx := context.Background()
	_, err := j.Claim(ctx, c)
	require.NoError(t, err)
	require.NoError(t, j.RecordObserved(ctx, c, id(9900), "https://pay.example.test/fixture", time.Time{}))
	return db, j, c, now
}
func TestPaymentReconcileSQLThousandPendingFairBoundedNoStarvation(t *testing.T) {
	db, j, c, now := pendingPollFixture(t)
	ctx := context.Background()
	a, err := j.Read(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	d, err := j.drafts.Read(ctx, c.OrderID, c.OwnerID)
	require.NoError(t, err)
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	for i := 1; i < 1000; i++ {
		owner, order, attempt := id(20000+i), id(30000+i), id(40000+i)
		_, err = tx.ExecContext(ctx, `INSERT INTO users(id,access_state,revision) VALUES($1,'enabled',1)`, owner)
		require.NoError(t, err)
		q := d.Quote.Snapshot()
		_, err = tx.ExecContext(ctx, `INSERT INTO orders(id,user_id,kind,schema_version,snapshot,snapshot_hash,amount_minor,currency,valid_until,account_revision,channel,status,created_at) VALUES($1,$2,$3,1,$4,$5,$6,$7,$8,1,'web','pending',$9)`, order, owner, q.Kind, string(d.Quote.Bytes()), d.Quote.Hash(), q.AmountMinor, q.Currency, d.ValidUntil, d.CreatedAt)
		require.NoError(t, err)
		server := a.Prepared.UnverifiedServerContext()
		server.OrderID = order
		server.OwnerID = owner
		server.Mapping.UserID = owner
		prepared, e := recovery.NewPreparedFromServer(owner, server, orderdraft.VerifyRecoverySnapshot)
		require.NoError(t, e)
		raw, e := json.Marshal(prepared.UnverifiedServerContext())
		require.NoError(t, e)
		_, err = tx.ExecContext(ctx, `INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,external_tx,state,created_at,recovery_context) VALUES($1,$2,$3,$4,$5,$6,'pending',$7,$8)`, attempt, order, owner, c.Provider, c.Merchant, id(50000+i), a.CreatedAt, string(raw))
		require.NoError(t, err)
	}
	require.NoError(t, tx.Commit())
	*now = now.Add(2 * time.Hour)
	seen := map[string]int{}
	var mu sync.Mutex
	p, err := NewPaymentReconciler(j, c.Provider, c.Merchant, paymentPollFixturePolicy(), func(_ context.Context, a AttemptRecord) error { mu.Lock(); seen[a.ID]++; mu.Unlock(); return nil })
	require.NoError(t, err)
	paymentPollFixtureClock(p, now)
	before, err := p.Metrics(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1000, before.Pending)
	require.EqualValues(t, 1000, before.OverAge)
	report, err := p.Run(ctx)
	require.NoError(t, err)
	require.Equal(t, 1000, report.Polled)
	require.Zero(t, report.Failed)
	require.Less(t, report.Elapsed, p.policy.RunBudget)
	require.Len(t, seen, 1000)
	for _, count := range seen {
		require.Equal(t, 1, count)
	}
	rebuilt, err := NewPaymentReconciler(j, c.Provider, c.Merchant, p.policy, p.poll)
	require.NoError(t, err)
	paymentPollFixtureClock(rebuilt, now)
	report, err = rebuilt.Run(ctx)
	require.NoError(t, err)
	require.Zero(t, report.Polled, "persistent due time survives reconstruction")
	t.Log("1000 scratch PG pending references visited once within explicit20s synthetic budget; no real PSP/RPS acceptance")
}
func TestPaymentReconcileSQLSingleScopeLeaderCancellationAndRelease(t *testing.T) {
	_, j, c, now := pendingPollFixture(t)
	entered := make(chan struct{})
	p, err := NewPaymentReconciler(j, c.Provider, c.Merchant, paymentPollFixturePolicy(), func(ctx context.Context, _ AttemptRecord) error { close(entered); <-ctx.Done(); return ctx.Err() })
	require.NoError(t, err)
	paymentPollFixtureClock(p, now)
	run, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { _, e := p.Run(run); result <- e }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("poll not entered")
	}
	_, err = p.Run(context.Background())
	require.ErrorIs(t, err, ErrPaymentReconcileBusy)
	cancel()
	require.ErrorIs(t, <-result, context.Canceled)
	report, err := p.Run(context.Background())
	require.NoError(t, err)
	require.Zero(t, report.Polled, "leader released; already claimed item remains cooled down")
}
func TestPaymentReconcileSQLLateExactConfirmationAndNoDuplicateMoney(t *testing.T) {
	db, m, provider, c, _, now, timing := moneyFixture(t)
	poll, err := VerifiedPaymentPoll(m, provider, func(context.Context, payment.ExactStatus) (ServerPaidTime, error) { return timing, nil })
	require.NoError(t, err)
	p, err := NewPaymentReconciler(m.journal, c.Provider, c.Merchant, paymentPollFixturePolicy(), poll)
	require.NoError(t, err)
	paymentPollFixtureClock(p, now)
	report, err := p.Run(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, report.Polled)
	require.Zero(t, report.Failed)
	a, err := m.journal.Read(context.Background(), c.ID, c.OwnerID)
	require.NoError(t, err)
	require.NoError(t, poll(context.Background(), a))
	events, jobs, rights := moneyCounts(t, db)
	require.Equal(t, 1, events)
	require.Equal(t, 1, jobs)
	require.Zero(t, rights)
}
func TestPaymentReconcileSQLUnknownWithoutIDRetainedPastAgeAndGrace(t *testing.T) {
	db, _, j, c, now := attemptFixtureSQL(t)
	ctx := context.Background()
	_, err := j.Claim(ctx, c)
	require.NoError(t, err)
	require.NoError(t, j.MarkUnknown(ctx, c))
	*now = now.Add(72 * time.Hour)
	calls := 0
	p, err := NewPaymentReconciler(j, c.Provider, c.Merchant, paymentPollFixturePolicy(), func(context.Context, AttemptRecord) error { calls++; return nil })
	require.NoError(t, err)
	paymentPollFixtureClock(p, now)
	report, err := p.Run(ctx)
	require.NoError(t, err)
	require.Zero(t, report.Polled)
	require.Zero(t, calls)
	metrics, err := p.Metrics(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, metrics.UnknownWithoutID)
	require.EqualValues(t, 1, metrics.OverAge)
	require.Equal(t, 72*time.Hour, metrics.OldestAge)
	var state string
	require.NoError(t, db.QueryRow(`SELECT state FROM payment_attempts WHERE id=$1`, c.ID).Scan(&state))
	require.Equal(t, "unknown", state)
}
