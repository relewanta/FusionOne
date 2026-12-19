package v1candidate

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func renewalSelection(t *testing.T, reader *CatalogReader, c DraftCommand) DraftCommand {
	t.Helper()
	terms, err := reader.Select(context.Background(), c.OfferID)
	require.NoError(t, err)
	c.SelectedTermsHash = terms.Hash()
	return c
}
func TestRenewalSQLTenToThreePreservesCurrentAndChargesFullNewTerm(t *testing.T) {
	db, d, c, now, a := periodFixture(t)
	ctx := context.Background()
	c.Devices = 10
	paidPeriodSource(t, db, d, c, *now, 1301)
	current, err := a.AllocatePaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	next := c
	next.ID = id(1330)
	next.Devices = 3
	paidPeriodSource(t, db, d, next, *now, 1331)
	future, err := a.AllocatePaid(ctx, next.ID, c.OwnerID)
	require.NoError(t, err)
	require.EqualValues(t, 101, future.Period.AmountMinor)
	v, err := a.ReadTerms(ctx, c.OwnerID)
	require.NoError(t, err)
	require.EqualValues(t, 10, v.Devices)
	require.Equal(t, current.Period.End, *v.Expiry)
	require.EqualValues(t, 3, v.NextPaid.Period.Devices)
	more := next
	more.ID = id(1360)
	paidPeriodSource(t, db, d, more, *now, 1361)
	tail, err := a.AllocatePaid(ctx, more.ID, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, future.Period.End, tail.Period.Start)
	incompatible := c
	incompatible.ID = id(1390)
	_, err = d.CreateOrdinary(ctx, incompatible)
	require.EqualError(t, err, "incompatible_future_configuration")
	*now = current.Period.End.Add(-time.Microsecond)
	v, err = a.ReadTerms(ctx, c.OwnerID)
	require.NoError(t, err)
	require.EqualValues(t, 10, v.Devices)
	*now = current.Period.End
	v, err = a.ReadTerms(ctx, c.OwnerID)
	require.NoError(t, err)
	require.EqualValues(t, 3, v.Devices)
	require.Equal(t, future.ID, v.Current.ID)
}
func TestRenewalSQLShortTenDoesNotRaiseOldYear(t *testing.T) {
	db, d, c, now, a := periodFixture(t)
	ctx := context.Background()
	reader, err := NewCatalogReader(ctx, db)
	require.NoError(t, err)
	exec(t, db, `UPDATE tariffs SET duration_days=365,base_price_minor=36500,extra_seat_rate='{"rate_minor":1,"basis_seconds":86400,"psp_minimum_minor":1,"rounding_policy":"half_up"}',revision=2 WHERE id=$1`, c.OfferID)
	c = renewalSelection(t, reader, c)
	c.Devices = 3
	paidPeriodSource(t, db, d, c, *now, 1401)
	old, err := a.AllocatePaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	exec(t, db, `UPDATE tariffs SET duration_days=1,base_price_minor=101,extra_seat_rate='{"rate_minor":2,"basis_seconds":86400,"psp_minimum_minor":1,"rounding_policy":"half_up"}',revision=3 WHERE id=$1`, c.OfferID)
	next := c
	next.ID = id(1430)
	next.Devices = 10
	next = renewalSelection(t, reader, next)
	paidPeriodSource(t, db, d, next, *now, 1431)
	short, err := a.AllocatePaid(ctx, next.ID, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, old.Period.End, short.Period.Start)
	require.Equal(t, 24*time.Hour, short.Period.End.Sub(short.Period.Start))
	require.EqualValues(t, 115, short.Period.AmountMinor)
	v, err := a.ReadTerms(ctx, c.OwnerID)
	require.NoError(t, err)
	require.EqualValues(t, 3, v.Devices)
	require.Equal(t, old.ID, v.Current.ID)
	require.Equal(t, old.Period.End, *v.Expiry)
	require.EqualValues(t, 10, v.NextPaid.Period.Devices)
	*now = old.Period.End
	v, err = a.ReadTerms(ctx, c.OwnerID)
	require.NoError(t, err)
	require.EqualValues(t, 10, v.Devices)
	require.Equal(t, short.Period.End, *v.Expiry)
}
func TestRenewalSQLCompetingPaidChoicesResolveWithoutLosingMoney(t *testing.T) {
	db, d, c, now, a := periodFixture(t)
	ctx := context.Background()
	paidPeriodSource(t, db, d, c, *now, 1501)
	_, err := a.AllocatePaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	first := c
	first.ID = id(1530)
	first.Devices = 3
	paidPeriodSource(t, db, d, first, *now, 1531)
	second := c
	second.ID = id(1560)
	second.Devices = 10
	paidPeriodSource(t, db, d, second, *now, 1561)
	start := make(chan struct{})
	var wg sync.WaitGroup
	out := make(chan error, 2)
	for _, selection := range []DraftCommand{first, second} {
		wg.Add(1)
		go func(c DraftCommand) {
			defer wg.Done()
			<-start
			_, err := a.AllocatePaid(ctx, c.ID, c.OwnerID)
			out <- err
		}(selection)
	}
	close(start)
	wg.Wait()
	close(out)
	ok, resolution := 0, 0
	for err := range out {
		if err == nil {
			ok++
		} else {
			require.ErrorIs(t, err, ErrAllocationResolution)
			resolution++
		}
	}
	require.Equal(t, 1, ok)
	require.Equal(t, 1, resolution)
	var paidCount, periods, blocked int
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM financial_events WHERE kind='paid'),(SELECT count(*) FROM access_periods),(SELECT count(*) FROM fulfillment_jobs WHERE state='resolution_required')`).Scan(&paidCount, &periods, &blocked))
	require.Equal(t, 3, paidCount)
	require.Equal(t, 2, periods)
	require.Equal(t, 1, blocked)
	v, err := a.ReadTerms(ctx, c.OwnerID)
	require.NoError(t, err)
	require.EqualValues(t, 4, v.Devices)
}
func TestRenewalSQLReplayRetainsQuoteAndNonpaidDoesNotSelectFutureCap(t *testing.T) {
	db, d, c, now, a := periodFixture(t)
	ctx := context.Background()
	paidPeriodSource(t, db, d, c, *now, 1601)
	current, err := a.AllocatePaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	old := c
	old.ID = id(1630)
	old.Devices = 10
	quote, err := d.CreateOrdinary(ctx, old)
	require.NoError(t, err)
	next := c
	next.ID = id(1660)
	next.Devices = 3
	paidPeriodSource(t, db, d, next, *now, 1661)
	_, err = a.AllocatePaid(ctx, next.ID, c.OwnerID)
	require.NoError(t, err)
	replay, err := d.CreateOrdinary(ctx, old)
	require.NoError(t, err)
	require.Equal(t, quote.Quote.Hash(), replay.Quote.Hash(), "frozen old quote is not silently repriced/replaced")
	policy := current.Policy.Snapshot()
	source := current.Period.Source
	source.Kind = "trial"
	source.Ref = "fixture-renew-trial"
	source.OrderID = ""
	_, err = a.GrantNonpaid(ctx, c.OwnerID, source, policy, 1)
	require.NoError(t, err)
	allowed := next
	allowed.ID = id(1690)
	_, err = d.CreateOrdinary(ctx, allowed)
	require.NoError(t, err)
	wrong := old
	wrong.ID = id(1691)
	_, err = d.CreateOrdinary(ctx, wrong)
	require.EqualError(t, err, "incompatible_future_configuration")
	// Policy identity is part of the complete future target, not just cap.
	exec(t, db, `UPDATE product_policy SET revision=revision+1`)
	reader, err := NewCatalogReader(ctx, db)
	require.NoError(t, err)
	allowed.ID = id(1692)
	terms, err := reader.Select(ctx, allowed.OfferID)
	require.NoError(t, err)
	require.NotEqual(t, terms.Snapshot().PolicyHash, current.Policy.Hash())
	allowed.SelectedTermsHash = terms.Hash()
	_, err = d.CreateOrdinary(ctx, allowed)
	require.ErrorIs(t, err, ErrInboundUnsafe, "new policy must first have its own separation proof")
	seedSafeInboundFixture(t, db, terms.Snapshot().PolicyHash, *now)
	_, err = d.CreateOrdinary(ctx, allowed)
	require.EqualError(t, err, "incompatible_future_configuration")
}
