package v1candidate

import (
	"context"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPurchaseActionsSQLConcurrentSameOrderAndUnknownNeverRecreates(t *testing.T) {
	db, checkout, journal, c, sim, _, now := checkoutFixture(t, false)
	a, err := NewPeriodAllocator(context.Background(), db, func() time.Time { return *now }, nil, nil)
	require.NoError(t, err)
	reads, err := NewOrderReads(a, journal.drafts)
	require.NoError(t, err)
	quotes, err := NewPurchaseQuotes(reads)
	require.NoError(t, err)
	quotes, err = quotes.WithCheckout(checkout)
	require.NoError(t, err)
	ctx := orderReadOwner(c.OwnerID)
	_, err = quotes.Open(context.Background(), c.OwnerID, c.OrderID, c.SnapshotHash)
	require.ErrorIs(t, err, actor.ErrForbidden)
	_, err = quotes.Open(ctx, c.OwnerID, c.OrderID, strings.Repeat("a", 64))
	require.ErrorIs(t, err, orderdraft.ErrSelectionChanged)
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := quotes.Open(ctx, c.OwnerID, c.OrderID, c.SnapshotHash); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	require.EqualValues(t, 1, sim.creates.Load())
	require.EqualValues(t, 1, sim.transactions.Load())
	var attempts int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM payment_attempts`).Scan(&attempts))
	require.Equal(t, 1, attempts)
	pending, err := quotes.Open(ctx, c.OwnerID, c.OrderID, c.SnapshotHash)
	require.NoError(t, err)
	require.Equal(t, "pending", pending.Status)
	require.Contains(t, pending.AllowedActions, "resume")
	require.NotEmpty(t, pending.PaymentURL)
	require.EqualValues(t, 1, sim.creates.Load())
	// Simulate restart after a result became ambiguous. No new create or resolve
	// is inferred by owner Pay; payment reconciliation remains a separate worker.
	exec(t, db, `UPDATE payment_attempts SET state='unknown'`)
	exec(t, db, `UPDATE orders SET status='unknown',allowed_actions=ARRAY['view','resolve','refund_request']`)
	restarted, err := NewPurchaseQuotes(reads)
	require.NoError(t, err)
	restarted, err = restarted.WithCheckout(checkout)
	require.NoError(t, err)
	unknown, err := restarted.Open(ctx, c.OwnerID, c.OrderID, c.SnapshotHash)
	require.NoError(t, err)
	require.Equal(t, "unknown", unknown.Status)
	require.NotContains(t, unknown.AllowedActions, "pay")
	require.Empty(t, unknown.PaymentURL)
	require.EqualValues(t, 1, sim.creates.Load())
}

func TestPurchaseActionsSQLConcurrentEquivalentDraftsReuseOneActiveInvoice(t *testing.T) {
	db, checkout, journal, c, sim, _, _ := checkoutFixture(t, false)
	a, err := NewPeriodAllocator(context.Background(), db, time.Now, nil, nil)
	require.NoError(t, err)
	reads, err := NewOrderReads(a, journal.drafts)
	require.NoError(t, err)
	quotes, err := NewPurchaseQuotes(reads)
	require.NoError(t, err)
	quotes, err = quotes.WithCheckout(checkout)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO orders(id,user_id,kind,schema_version,snapshot,snapshot_hash,amount_minor,currency,valid_until,account_revision,channel,status,allowed_actions,created_at)
	 SELECT $2,user_id,kind,schema_version,snapshot,snapshot_hash,amount_minor,currency,valid_until,account_revision,channel,'draft',allowed_actions,created_at+interval '1 microsecond'
	 FROM orders WHERE id=$1`, c.OrderID, id(90))
	require.NoError(t, err)
	second, err := journal.drafts.Read(context.Background(), id(90), c.OwnerID)
	require.NoError(t, err)

	ctx := orderReadOwner(c.OwnerID)
	type result struct {
		view orderdto.ReadView
		err  error
	}
	results := make(chan result, 2)
	for _, orderID := range []string{c.OrderID, second.ID} {
		go func(id string) {
			view, openErr := quotes.Open(ctx, c.OwnerID, id, c.SnapshotHash)
			results <- result{view: view, err: openErr}
		}(orderID)
	}
	first, secondResult := <-results, <-results
	require.NoError(t, first.err)
	require.NoError(t, secondResult.err)
	require.Equal(t, first.view.ID, secondResult.view.ID)
	require.EqualValues(t, 1, sim.creates.Load())
	require.EqualValues(t, 1, sim.transactions.Load())
	var active int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM payment_attempts WHERE state IN ('creating','unknown','pending')`).Scan(&active))
	require.Equal(t, 1, active)
}

func TestPurchaseActionsSQLOptionsOwnedAndNoImplicitPSP(t *testing.T) {
	db, d, c, _, a := periodFixture(t)
	seedBypassPackage(t, db, 101)
	reads, err := NewOrderReads(a, d)
	require.NoError(t, err)
	quotes, err := NewPurchaseQuotes(reads)
	require.NoError(t, err)
	options, err := quotes.Options(orderReadOwner(c.OwnerID), c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, c.OwnerID, options.OwnerRef)
	require.Len(t, options.Offers, 2)
	require.Len(t, options.Packages, 1)
	require.EqualValues(t, 10_000_000_000, options.Packages[0].Bytes)
	require.EqualValues(t, 3, options.Offers[0].IncludedDevices)
	require.EqualValues(t, 10, options.MaximumDevices)
	require.False(t, options.PaymentsAvailable)
	_, err = quotes.Options(orderReadOwner(userB), c.OwnerID)
	require.ErrorIs(t, err, actor.ErrForbidden)
}

func TestPurchasePreviewAvailableWithoutPaymentPolicyAndCreatesNoOrder(t *testing.T) {
	db, d, c, _, a := periodFixture(t)
	d.policy.Limits = orderdraft.Limits{}
	reads, err := NewOrderReads(a, d)
	require.NoError(t, err)
	quotes, err := NewPurchaseQuotes(reads)
	require.NoError(t, err)
	ctx := orderReadOwner(c.OwnerID)
	options, err := quotes.Options(ctx, c.OwnerID)
	require.NoError(t, err)
	require.EqualValues(t, 10, options.MaximumDevices)
	require.False(t, options.PaymentsAvailable)
	require.Equal(t, "payment_integration_not_configured", options.PaymentsUnavailableReason)
	preview, err := quotes.Preview(ctx, c.OwnerID, orderdto.Request{
		SchemaVersion: 1,
		OwnerRef:      c.OwnerID,
		Kind:          "ordinary_period",
		ProductRef:    c.OfferID,
		Quantity:      5,
		Currency:      "RUB",
		Revision:      options.Conditions.Revision,
	}, "")
	require.NoError(t, err)
	require.Equal(t, c.OwnerID, preview.OwnerRef)
	require.EqualValues(t, 5, preview.Quantity)
	require.Greater(t, preview.AmountMinor, int64(0))
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM orders WHERE user_id=$1`, c.OwnerID).Scan(&count))
	require.Zero(t, count)
	_, err = quotes.Select(ctx, c.OwnerID, "web", orderdto.Request{
		SchemaVersion: 1,
		OwnerRef:      c.OwnerID,
		Kind:          "ordinary_period",
		ProductRef:    c.OfferID,
		Quantity:      5,
		Currency:      "RUB",
		Revision:      options.Conditions.Revision,
	}, "")
	require.ErrorIs(t, err, orderdraft.ErrCapabilityRequired)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM orders WHERE user_id=$1`, c.OwnerID).Scan(&count))
	require.Zero(t, count)
}

func TestPurchasePreviewUsesAutomaticDiscountAndReturnsCostBreakdown(t *testing.T) {
	db, d, c, now, a := periodFixture(t)
	reads, err := NewOrderReads(a, d)
	require.NoError(t, err)
	quotes, err := NewPurchaseQuotes(reads)
	require.NoError(t, err)
	d.promos = &PromoStore{drafts: d, a: a}
	exec(t, db, `INSERT INTO promo_definitions(code,kind,reward,max_uses,only_new,terms) VALUES('AUTO10','discount',10,10,false,'{}')`)
	exec(t, db, `INSERT INTO promo_grants(ref,user_id,code,kind,reward,terms,state,revision,redeemed_at) VALUES($1,$2,'AUTO10','discount',10,'{}','available',1,$3)`, id(9000), c.OwnerID, *now)
	options, err := quotes.Options(orderReadOwner(c.OwnerID), c.OwnerID)
	require.NoError(t, err)
	preview, err := quotes.Preview(orderReadOwner(c.OwnerID), c.OwnerID, orderdto.Request{
		SchemaVersion: 1,
		OwnerRef:      c.OwnerID,
		Kind:          "ordinary_period",
		ProductRef:    c.OfferID,
		Quantity:      5,
		Currency:      "RUB",
		Revision:      options.Conditions.Revision,
	}, "")
	require.NoError(t, err)
	require.EqualValues(t, 10, preview.DiscountPercent)
	require.EqualValues(t, 276, preview.AmountMinor)
	require.EqualValues(t, 91, preview.BaseAmountMinor)
	require.EqualValues(t, 185, preview.ExtraDevicesAmountMinor)
	require.Equal(t, preview.AmountMinor, preview.BaseAmountMinor+preview.ExtraDevicesAmountMinor)
}

func TestPurchaseActionsSQLBypassBalanceUsesCommittedGrantLedger(t *testing.T) {
	db, d, c, _, a := periodFixture(t)
	reads, err := NewOrderReads(a, d)
	require.NoError(t, err)
	quotes, err := NewPurchaseQuotes(reads)
	require.NoError(t, err)
	exec(t, db, `INSERT INTO bypass_grants(id,user_id,source_kind,source_ref,credited_bytes,allocated_used_bytes,refunded_unused_bytes,actor,reason)
	 VALUES($1,$2,'operator','synthetic_balance_fixture',5000000000,1000000000,500000000,'fixture','test')`, id(39001), c.OwnerID)
	got, err := quotes.BypassBalance(orderReadOwner(c.OwnerID), c.OwnerID)
	require.NoError(t, err)
	require.EqualValues(t, 5_000_000_000, got.PurchasedBytes)
	require.EqualValues(t, 1_000_000_000, got.UsedBytes)
	require.EqualValues(t, 3_500_000_000, got.RemainingBytes)
	_, err = quotes.BypassBalance(orderReadOwner(userB), c.OwnerID)
	require.ErrorIs(t, err, actor.ErrForbidden)
}

func TestPurchaseOptionsSQLPersistedPauseClosesAvailability(t *testing.T) {
	db, m, provider, c, _, now, _ := moneyFixture(t)
	a, err := NewPeriodAllocator(t.Context(), db, func() time.Time { return *now }, nil, nil)
	require.NoError(t, err)
	reads, err := NewOrderReads(a, m.journal.drafts)
	require.NoError(t, err)
	quotes, err := NewPurchaseQuotes(reads)
	require.NoError(t, err)
	checkout, err := NewSnapshotCheckout(m.journal, provider)
	require.NoError(t, err)
	quotes, err = quotes.WithCheckout(checkout)
	require.NoError(t, err)
	ctx := orderReadOwner(c.OwnerID)
	before, err := quotes.Options(ctx, c.OwnerID)
	require.NoError(t, err)
	require.True(t, before.PaymentsAvailable)
	sales, owner, _ := fixtureSales(t, db, now)
	var revision int64
	require.NoError(t, db.QueryRow(`SELECT revision FROM sales_policy WHERE scope='all'`).Scan(&revision))
	_, err = sales.Change(owner, SalesChange{ID: uuid.NewString(), Scope: "all", Mode: "paused", Reason: "T095_availability", ExpectedRevision: revision})
	require.NoError(t, err)
	after, err := quotes.Options(ctx, c.OwnerID)
	require.NoError(t, err)
	require.False(t, after.PaymentsAvailable)
}
