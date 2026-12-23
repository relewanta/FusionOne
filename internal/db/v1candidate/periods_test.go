package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/entitlement"
)

// These authorities are LOCAL fixtures, not real staff/Node evidence.
type periodFixtureAuthority struct{ deny bool }

func (f periodFixtureAuthority) AuthorizeNonpaid(_ context.Context, _ string, _ int64, _ entitlement.Source, _ catalog.ServerPolicy, _ int64) error {
	if f.deny {
		return errors.New("fixture_actor_denied")
	}
	return nil
}
func (f periodFixtureAuthority) VerifyActivation(_ context.Context, _ ActivationBoundary) error {
	if f.deny {
		return ErrActivationProof
	}
	return nil
}
func periodFixture(t *testing.T) (*sql.DB, *DraftStore, DraftCommand, *time.Time, *PeriodAllocator) {
	t.Helper()
	db, _, draft, c, now := draftFixture(t)
	a, err := NewPeriodAllocator(context.Background(), db, func() time.Time { return *now }, periodFixtureAuthority{}, periodFixtureAuthority{})
	require.NoError(t, err)
	return db, draft, c, now, a
}

// Seed an already verified paid source: no assertion about real PSP behavior.
func paidPeriodSource(t *testing.T, db *sql.DB, d *DraftStore, c DraftCommand, at time.Time, n int) {
	t.Helper()
	q, err := d.CreateOrdinary(context.Background(), c)
	require.NoError(t, err)
	exec(t, db, `INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,external_tx,state,provider_status) VALUES($1,$2,$3,'fixture','fixture',$4,'terminal','CONFIRMED')`, id(n), c.ID, c.OwnerID, id(n))
	exec(t, db, `INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at,applied_at) VALUES($1,$2,$3,$4,'paid',$5,'RUB',$6,'{"fixture":true}','fixture-verified',$7,$8,$9)`, id(n+1), c.ID, c.OwnerID, id(n), q.Quote.Snapshot().AmountMinor, "fixture-paid/"+c.ID, at.Add(-2*time.Second), at.Add(-time.Second), at)
	exec(t, db, `UPDATE orders SET status='paid' WHERE id=$1`, c.ID)
	exec(t, db, `INSERT INTO fulfillment_jobs(order_id,user_id,paid_event_id,state,created_at,updated_at) VALUES($1,$2,$3,'pending',$4,$4)`, c.ID, c.OwnerID, id(n+1), at)
}
func boundary(p PeriodTerms, at time.Time) ActivationBoundary {
	return ActivationBoundary{AccountRevision: 1, OwnerID: p.OwnerID, PeriodID: p.ID, PolicyHash: p.PolicyHash, AnchorVersion: p.AnchorVersion, Devices: p.Period.Devices, Start: p.Period.Start, End: p.Period.End, ConfirmedAt: at}
}

func TestPeriodSQLMillisecondStart(t *testing.T) {
	db, drafts, command, now, allocator := periodFixture(t)
	*now = now.Add(123456 * time.Microsecond)
	paidPeriodSource(t, db, drafts, command, *now, 4701)
	allocator.EnableMillisecondStart()
	paidAt := now.Add(-2 * time.Second)
	p, err := allocator.AllocatePaid(t.Context(), command.ID, command.OwnerID)
	require.NoError(t, err)
	require.Equal(t, now.Truncate(time.Millisecond).Add(time.Millisecond), p.Period.Start)
	require.Equal(t, 24*time.Hour, p.Period.End.Sub(p.Period.Start))
	require.Equal(t, paidAt, p.Period.PaidAt)
	observed := p.Period.Start.Add(11*time.Second + 345678*time.Microsecond)
	*now = observed.Add(time.Millisecond)
	p, err = allocator.ConfirmActivation(t.Context(), boundary(p, observed))
	require.NoError(t, err)
	require.Equal(t, observed.Truncate(time.Millisecond).Add(time.Millisecond), p.Period.Start)
	require.Equal(t, observed, p.Period.AppliedAt)
	require.Equal(t, paidAt, p.Period.PaidAt)
	require.Equal(t, 24*time.Hour, p.Period.End.Sub(p.Period.Start))
}
func TestPeriodSQLWholeCurrentNextAndClockTransitions(t *testing.T) {
	db, d, c, now, a := periodFixture(t)
	ctx := context.Background()
	paidPeriodSource(t, db, d, c, *now, 501)
	first, err := a.AllocatePaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	require.True(t, first.Period.NeedsAnchor)
	_, err = a.ConfirmActivation(ctx, boundary(first, *now))
	require.NoError(t, err)
	second := c
	second.ID = id(530)
	second.Devices = 5
	paidPeriodSource(t, db, d, second, *now, 531)
	future, err := a.AllocatePaid(ctx, second.ID, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, first.Period.End, future.Period.Start)
	v, err := a.ReadTerms(ctx, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, first.ID, v.Current.ID)
	require.EqualValues(t, 4, v.Devices)
	require.Equal(t, future.ID, v.NextPaid.ID)
	require.Equal(t, first.Period.End, *v.Expiry)
	require.Equal(t, first.Period.End, *v.ordinaryExpiry)
	require.Equal(t, future.Period.End, *v.SubscriptionExpiry)
	var status, job string
	require.NoError(t, db.QueryRow(`SELECT o.status,j.state FROM orders o JOIN fulfillment_jobs j ON j.order_id=o.id WHERE o.id=$1`, second.ID).Scan(&status, &job))
	require.Equal(t, "purchased_scheduled", status)
	require.Equal(t, status, job)
	var firstNoticeKind string
	require.NoError(t, db.QueryRow(`SELECT kind FROM notification_outbox WHERE event_key=$1`, "r1-payment:"+c.ID).Scan(&firstNoticeKind))
	require.Equal(t, "purchase_first", firstNoticeKind)
	*now = first.Period.End // exact half-open UTC/leap-year boundary, no sleep
	_, err = a.ConfirmActivation(ctx, boundary(future, *now))
	require.NoError(t, err)
	v, err = a.ReadTerms(ctx, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, future.ID, v.Current.ID)
	require.EqualValues(t, 5, v.Devices)
	require.Nil(t, v.Next)
	var renewalNotices int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM notification_outbox WHERE event_key=$1 AND kind='purchase_renewal'`, "r1-payment:"+second.ID).Scan(&renewalNotices))
	require.Equal(t, 1, renewalNotices)
	require.Greater(t, v.Generation, int64(1))
	same, err := a.ReadTerms(ctx, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, v.Generation, same.Generation)
	*now = future.Period.End
	v, err = a.ReadTerms(ctx, c.OwnerID)
	require.NoError(t, err)
	require.Nil(t, v.Current)
	require.Zero(t, v.Devices)
	require.Nil(t, v.Expiry)
	require.Nil(t, v.NextTransition)
	replay, err := a.AllocatePaid(ctx, second.ID, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, future.ID, replay.ID)
	var periods int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM access_periods`).Scan(&periods))
	require.Equal(t, 2, periods)
}
func TestPeriodSQLConcurrentPaidAndNonpaidHaveOneSource(t *testing.T) {
	db, d, c, now, a := periodFixture(t)
	ctx := context.Background()
	paidPeriodSource(t, db, d, c, *now, 601)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	ids := make(chan string, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); p, err := a.AllocatePaid(ctx, c.ID, c.OwnerID); errs <- err; ids <- p.ID }()
	}
	wg.Wait()
	close(errs)
	close(ids)
	for err := range errs {
		require.NoError(t, err)
	}
	var unique string
	for id := range ids {
		if unique == "" {
			unique = id
		}
		require.Equal(t, unique, id)
	}
	p, err := a.AllocatePaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	policy := p.Policy.Snapshot()
	source := entitlement.Source{Kind: "promo_days", Ref: "fixture/promo/one", Actor: "fixture-actor", Reason: "fixture-approved"}
	errs = make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := a.GrantNonpaid(ctx, c.OwnerID, source, policy, 1); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	var count, money int
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM access_periods),(SELECT count(*) FROM financial_events)`).Scan(&count, &money))
	require.Equal(t, 2, count)
	require.Equal(t, 1, money)
	_, err = a.GrantNonpaid(ctx, userB, source, policy, 1)
	require.Error(t, err, "global source cannot grant to another owner")
	_, err = a.AllocatePaid(ctx, c.ID, userB)
	require.Error(t, err)
}
func TestPeriodSQLAllNonpaidSourcesUseSameAllocatorWithoutMoney(t *testing.T) {
	db, _, c, now, a := periodFixture(t)
	ctx := context.Background()
	policy := catalog.ServerPolicy{ID: id(1), Revision: 1, IncludedDevices: 3, SquadUUIDs: []string{"40000000-0000-4000-8000-000000000001"}}
	start := *now
	for _, kind := range []string{"trial", "promo_days", "automation", "operator"} {
		source := entitlement.Source{Kind: kind, Ref: "fixture/" + kind, Actor: "fixture-actor", Reason: "approved-fixture"}
		p, err := a.GrantNonpaid(ctx, c.OwnerID, source, policy, 1)
		require.NoError(t, err)
		require.Equal(t, start, p.Period.Start)
		require.EqualValues(t, 3, p.Period.Devices)
		require.Empty(t, p.Period.Source.OrderID)
		require.False(t, p.Period.NeedsAnchor)
		start = p.Period.End
		_, err = a.GrantNonpaid(ctx, c.OwnerID, source, policy, 2)
		require.ErrorIs(t, err, ErrAllocationResolution)
	}
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM financial_events`).Scan(&count))
	require.Zero(t, count)
	denied, err := NewPeriodAllocator(ctx, db, func() time.Time { return *now }, nil, nil)
	require.NoError(t, err)
	_, err = denied.GrantNonpaid(ctx, c.OwnerID, entitlement.Source{}, policy, 1)
	require.Error(t, err)
	_, err = denied.ConfirmActivation(ctx, ActivationBoundary{})
	require.ErrorIs(t, err, ErrActivationProof)
}
func TestPeriodSQLActivationCompensatesOnlyOnceAndNeedsFinalReceipt(t *testing.T) {
	db, d, c, now, a := periodFixture(t)
	ctx := context.Background()
	paidPeriodSource(t, db, d, c, *now, 701)
	p, err := a.AllocatePaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	next := c
	next.ID = id(730)
	paidPeriodSource(t, db, d, next, *now, 731)
	tail, err := a.AllocatePaid(ctx, next.ID, c.OwnerID)
	require.NoError(t, err)
	originalStart := p.Period.Start
	originalEnd := p.Period.End
	*now = now.Add(7 * time.Second)
	oldBoundary := boundary(p, *now)
	shifted, err := a.ConfirmActivation(ctx, oldBoundary)
	require.NoError(t, err)
	require.Equal(t, originalStart.Add(7*time.Second), shifted.Period.Start)
	require.Equal(t, originalEnd.Add(7*time.Second), shifted.Period.End)
	require.Equal(t, originalStart, shifted.Period.AllocatedStart)
	require.Equal(t, originalEnd, shifted.Period.AllocatedEnd)
	require.EqualValues(t, 2, shifted.AnchorVersion)
	require.EqualValues(t, 1, shifted.AppliedAnchorVersion)
	*now = now.Add(13 * time.Second)
	_, err = a.ConfirmActivation(ctx, oldBoundary)
	require.ErrorIs(t, err, ErrActivationProof)
	final, err := a.ConfirmActivation(ctx, boundary(shifted, *now))
	require.NoError(t, err)
	require.Equal(t, shifted.Period.Start, final.Period.Start)
	require.Equal(t, shifted.Period.End, final.Period.End)
	require.Equal(t, final.AnchorVersion, final.AppliedAnchorVersion)
	_, err = a.ConfirmActivation(ctx, boundary(final, *now))
	require.NoError(t, err)
	v, err := a.ReadTerms(ctx, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "active", v.Current.State)
	require.Equal(t, tail.Period.Start.Add(7*time.Second), v.Next.Period.Start)
	var count int
	var delay int64
	require.NoError(t, db.QueryRow(`SELECT count(*),max(delay_microseconds) FROM activation_compensations`).Scan(&count, &delay))
	require.Equal(t, 1, count)
	require.EqualValues(t, 7000000, delay)
	var status string
	require.NoError(t, db.QueryRow(`SELECT status FROM orders WHERE id=$1`, c.ID).Scan(&status))
	require.Equal(t, "fulfilled", status)
	reject(t, db, `UPDATE activation_compensations SET delay_microseconds=0`)
	reject(t, db, `UPDATE access_periods SET allocated_ends_at=allocated_ends_at+interval '1 day' WHERE id=$1`, p.ID)
}
func TestPeriodSQLBansConflictsAndAtomicRollbackPreserveMoney(t *testing.T) {
	db, d, c, now, a := periodFixture(t)
	ctx := context.Background()
	paidPeriodSource(t, db, d, c, *now, 801)
	exec(t, db, `CREATE FUNCTION fixture_period_failure() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture_fault'; END $$; CREATE TRIGGER fixture_period_failure BEFORE INSERT ON access_periods FOR EACH ROW EXECUTE FUNCTION fixture_period_failure()`)
	_, err := a.AllocatePaid(ctx, c.ID, c.OwnerID)
	require.Error(t, err)
	var periods, money int
	var state string
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM access_periods),(SELECT count(*) FROM financial_events),(SELECT state FROM fulfillment_jobs WHERE order_id=$1)`, c.ID).Scan(&periods, &money, &state))
	require.Zero(t, periods)
	require.Equal(t, 1, money)
	require.Equal(t, "pending", state)
	exec(t, db, `DROP TRIGGER fixture_period_failure ON access_periods`)
	exec(t, db, `UPDATE users SET access_state='banned',disabled_reason='fixture',revision=revision+1 WHERE id=$1`, c.OwnerID)
	_, err = a.AllocatePaid(ctx, c.ID, c.OwnerID)
	require.ErrorIs(t, err, ErrAllocationResolution)
	v, err := a.ReadTerms(ctx, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "banned", v.AccountState)
	require.Zero(t, v.Devices)
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM access_periods),(SELECT count(*) FROM financial_events),(SELECT state FROM fulfillment_jobs WHERE order_id=$1)`, c.ID).Scan(&periods, &money, &state))
	require.Zero(t, periods)
	require.Equal(t, 1, money)
	require.Equal(t, "resolution_required", state)
}
func TestPeriodSQLPaidJobRequiresActualPaidKind(t *testing.T) {
	db, d, c, now, _ := periodFixture(t)
	paidPeriodSource(t, db, d, c, *now, 901)
	// A valid FK to a refund is still not a paid source.
	exec(t, db, `INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at,applied_at) SELECT $1,order_id,user_id,attempt_id,'refund',amount_minor,currency,'fixture-refund','{"fixture":true}',actor,paid_at,received_at,applied_at FROM financial_events WHERE id=$2`, id(903), id(902))
	reject(t, db, `UPDATE fulfillment_jobs SET paid_event_id=$1 WHERE order_id=$2`, id(903), c.ID)
	// INSERT guard independently of immutable UPDATE guard.
	exec(t, db, `ALTER TABLE fulfillment_jobs DISABLE TRIGGER immutable_fulfillment`)
	exec(t, db, `DELETE FROM fulfillment_jobs WHERE order_id=$1`, c.ID)
	exec(t, db, `ALTER TABLE fulfillment_jobs ENABLE TRIGGER immutable_fulfillment`)
	reject(t, db, `INSERT INTO fulfillment_jobs(order_id,user_id,paid_event_id,state,created_at,updated_at) VALUES($1,$2,$3,'pending',$4,$4)`, c.ID, c.OwnerID, id(903), *now)
}
func TestPeriodSQLMoneyRecorderFeedsAllocatorWithoutInventedFacts(t *testing.T) {
	db, m, provider, c, _, now, timing := moneyFixture(t)
	ctx := context.Background()
	money, err := m.RecordVerified(ctx, verifiedMoney(t, m, provider, c), timing)
	require.NoError(t, err)
	a, err := NewPeriodAllocator(ctx, db, func() time.Time { return *now }, nil, nil)
	require.NoError(t, err)
	p, err := a.AllocatePaid(ctx, c.OrderID, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, timing.PaidAt, p.Period.PaidAt)
	require.Equal(t, *now, p.Period.ReceivedAt)
	require.Equal(t, *now, p.Period.AllocatedAt)
	require.Equal(t, c.OrderID, p.Period.Source.OrderID)
	var source string
	require.NoError(t, db.QueryRow(`SELECT paid_event_id FROM fulfillment_jobs WHERE order_id=$1`, c.OrderID).Scan(&source))
	require.Equal(t, money.EventID, source)
	_, err = a.ConfirmActivation(ctx, boundary(p, *now))
	require.ErrorIs(t, err, ErrActivationProof, "no real terminal verifier available")
}

func TestPeriodSQLVerifiedPaymentWithoutProviderTime(t *testing.T) {
	db, m, provider, c, _, now, _ := moneyFixture(t)
	ctx := context.Background()
	money, err := m.RecordVerified(ctx, verifiedMoney(t, m, provider, c), ServerPaidTime{})
	require.NoError(t, err)
	require.Equal(t, "pending", money.JobState)
	a, err := NewPeriodAllocator(ctx, db, func() time.Time { return *now }, nil, nil)
	require.NoError(t, err)
	p, err := a.AllocatePaid(ctx, c.OrderID, c.OwnerID)
	require.NoError(t, err)
	require.True(t, p.Period.PaidAt.IsZero())
	require.True(t, p.Period.AllocatedAt.Equal(*now))
	read, err := a.ReadTerms(ctx, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, p.ID, read.Current.ID)
	require.True(t, read.Current.Period.PaidAt.IsZero())
}
func TestPeriodSQLActivationAccountRevisionAndTargetFences(t *testing.T) {
	db, d, c, now, a := periodFixture(t)
	ctx := context.Background()
	paidPeriodSource(t, db, d, c, *now, 1001)
	p, err := a.AllocatePaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	old := boundary(p, *now)
	initial, err := a.ReadTerms(ctx, c.OwnerID)
	require.NoError(t, err)
	exec(t, db, `UPDATE users SET access_state='banned',disabled_reason='fixture',revision=2 WHERE id=$1`, c.OwnerID)
	_, err = a.ConfirmActivation(ctx, old)
	require.ErrorIs(t, err, ErrActivationProof)
	exec(t, db, `UPDATE users SET access_state='enabled',disabled_reason=NULL,revision=3 WHERE id=$1`, c.OwnerID)
	_, err = a.ConfirmActivation(ctx, old)
	require.ErrorIs(t, err, ErrActivationProof, "ABA receipt remains stale")
	v, err := a.ReadTerms(ctx, c.OwnerID)
	require.NoError(t, err)
	require.Greater(t, v.Generation, initial.Generation)
	require.EqualValues(t, 3, v.AccountRevision)
	current := old
	current.AccountRevision = v.AccountRevision
	mismatch := current
	mismatch.Devices++
	_, err = a.ConfirmActivation(ctx, mismatch)
	require.ErrorIs(t, err, ErrActivationProof)
	denied, err := NewPeriodAllocator(ctx, db, func() time.Time { return *now }, nil, periodFixtureAuthority{deny: true})
	require.NoError(t, err)
	_, err = denied.ConfirmActivation(ctx, current)
	require.ErrorIs(t, err, ErrActivationProof)
	confirmed, err := a.ConfirmActivation(ctx, current)
	require.NoError(t, err)
	require.EqualValues(t, 1, confirmed.AnchorVersion)
	require.Equal(t, confirmed.AnchorVersion, confirmed.AppliedAnchorVersion)
	reject(t, db, `UPDATE access_periods SET activation_confirmed_at=NULL,needs_activation_anchor=true WHERE id=$1`, p.ID)
	reject(t, db, `DELETE FROM access_periods WHERE id=$1`, p.ID)
}
func TestPeriodSQLFutureConflictAndContinuousBoundaryNeverReallocate(t *testing.T) {
	db, d, c, now, a := periodFixture(t)
	ctx := context.Background()
	paidPeriodSource(t, db, d, c, *now, 1101)
	first, err := a.AllocatePaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	next := c
	next.ID = id(1130)
	next.Devices = 5
	paidPeriodSource(t, db, d, next, *now, 1131)
	conflict := c
	conflict.ID = id(1160)
	paidPeriodSource(t, db, d, conflict, *now, 1161) // old quote accepted before the competing future source
	future, err := a.AllocatePaid(ctx, next.ID, c.OwnerID)
	require.NoError(t, err)
	_, err = a.AllocatePaid(ctx, conflict.ID, c.OwnerID)
	require.ErrorIs(t, err, ErrAllocationResolution)
	*now = first.Period.End // no sleep or clock dependence
	replay, err := a.AllocatePaid(ctx, next.ID, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, future.ID, replay.ID)
	require.False(t, replay.Period.NeedsAnchor)
	*now = now.Add(8 * time.Second)
	confirmed, err := a.ConfirmActivation(ctx, boundary(replay, *now))
	require.NoError(t, err)
	require.Equal(t, future.Period.Start, confirmed.Period.Start)
	require.Equal(t, future.Period.End, confirmed.Period.End)
	var count, periods, money int
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM activation_compensations),(SELECT count(*) FROM access_periods),(SELECT count(*) FROM financial_events)`).Scan(&count, &periods, &money))
	require.Zero(t, count)
	require.Equal(t, 2, periods)
	require.Equal(t, 3, money)
}
func TestPeriodSQLActivationCannotGiftAnAddon(t *testing.T) {
	db, d, c, now, a := periodFixture(t)
	ctx := context.Background()
	paidPeriodSource(t, db, d, c, *now, 1201)
	p, err := a.AllocatePaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	order(t, db, 1230, c.OwnerID, "device_extension")
	paid(t, db, 1230, c.OwnerID)
	exec(t, db, `INSERT INTO device_extensions VALUES($1,$2,$3,$4,1,$5,$6,1,'active')`, id(1240), id(1230), c.OwnerID, p.ID, p.Period.Start, p.Period.End)
	*now = now.Add(5 * time.Second)
	_, err = a.ConfirmActivation(ctx, boundary(p, *now))
	require.ErrorIs(t, err, ErrAllocationResolution)
	var start, end time.Time
	require.NoError(t, db.QueryRow(`SELECT starts_at,ends_at FROM device_extensions WHERE id=$1`, id(1240)).Scan(&start, &end))
	require.Equal(t, p.Period.Start, start)
	require.Equal(t, p.Period.End, end)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM activation_compensations`).Scan(&count))
	require.Zero(t, count)
}

func TestPeriodSQLMillisecondLegacyBoundsRemainUnchanged(t *testing.T) {
	db, drafts, c, now, a := periodFixture(t)
	*now = now.Add(123456 * time.Microsecond)
	paidPeriodSource(t, db, drafts, c, *now, 4751)
	old, err := a.AllocatePaid(t.Context(), c.ID, c.OwnerID)
	require.NoError(t, err)
	a.EnableMillisecondStart()
	*now = now.Add(2 * time.Second)
	_, err = a.ConfirmActivation(t.Context(), boundary(old, now.Add(-time.Millisecond)))
	require.ErrorIs(t, err, ErrAllocationResolution)
	next := c
	next.ID = id(4760)
	paidPeriodSource(t, db, drafts, next, *now, 4761)
	_, err = a.AllocatePaid(t.Context(), next.ID, next.OwnerID)
	require.ErrorIs(t, err, ErrAllocationResolution)
	var start, end time.Time
	require.NoError(t, db.QueryRow(`SELECT starts_at,ends_at FROM access_periods WHERE id=$1`, old.ID).Scan(&start, &end))
	require.Equal(t, old.Period.Start, start)
	require.Equal(t, old.Period.End, end)
	var events, periods int
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM financial_events WHERE user_id=$1 AND kind='paid'),(SELECT count(*) FROM access_periods WHERE user_id=$1)`, c.OwnerID).Scan(&events, &periods))
	require.Equal(t, 2, events)
	require.Equal(t, 1, periods)
}
