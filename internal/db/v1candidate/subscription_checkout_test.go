package v1candidate

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/payment"
)

type failingCheckoutCancellation struct {
	CheckoutTransport
	calls int
}

func (p *failingCheckoutCancellation) CancelUnpaid(context.Context, payment.ExactContext, string) (payment.ExactStatus, error) {
	p.calls++
	return payment.ExactStatus{}, errors.New("fixture cancellation timeout")
}

func TestSubscriptionCheckoutSQLReplacementReplayAndLatePayment(t *testing.T) {
	db, checkout, journal, _, sim, _, now := checkoutFixture(t, true)
	ctx := orderReadOwner(userA)
	allocator, err := NewPeriodAllocator(ctx, db, journal.drafts.now, periodFixtureAuthority{}, periodFixtureAuthority{})
	require.NoError(t, err)
	reads, err := NewOrderReads(allocator, journal.drafts)
	require.NoError(t, err)
	quotes, err := NewPurchaseQuotes(reads)
	require.NoError(t, err)
	quotes, err = quotes.WithCheckout(checkout)
	require.NoError(t, err)
	options, err := quotes.Options(ctx, userA)
	require.NoError(t, err)
	var selected PurchaseOffer
	for _, offer := range options.Offers {
		if offer.ID == id(2) {
			selected = offer
		}
	}
	require.NotEmpty(t, selected.ID)
	selection := orderdto.Request{SchemaVersion: 1, OwnerRef: userA, Kind: "ordinary_period", ProductRef: selected.ID,
		Quantity: selected.Devices, Currency: "RUB", Revision: options.Conditions.Revision}
	estimate, err := quotes.Preview(ctx, userA, selection, "")
	require.NoError(t, err)
	require.Equal(t, selected.AmountMinor, estimate.AmountMinor)
	require.Zero(t, sim.creates.Load())
	var drafts int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM orders`).Scan(&drafts))
	require.Equal(t, 1, drafts, "the estimate creates no new order")
	intent := PurchaseIntent{Key: uuid.NewString(), Method: 2, Amount: estimate.AmountMinor}

	// Concurrent confirms and opens of the same intent produce a single invoice.
	const requests = 4
	results := make(chan orderdto.ReadView, requests)
	failures := make(chan error, requests)
	var wg sync.WaitGroup
	for range requests {
		wg.Go(func() {
			draft, err := quotes.SelectSubscription(ctx, userA, "web", selection, "", intent)
			if err == nil {
				draft, err = quotes.Open(ctx, userA, draft.ID, draft.Purchased.SnapshotHash)
			}
			results <- draft
			failures <- err
		})
	}
	wg.Wait()
	var orderID string
	for range requests {
		require.NoError(t, <-failures)
		result := <-results
		if orderID == "" {
			orderID = result.ID
		}
		require.Equal(t, orderID, result.ID)
	}
	require.EqualValues(t, 1, sim.creates.Load())
	first, err := reads.CurrentSubscription(ctx, userA)
	require.NoError(t, err)
	require.NotNil(t, first)
	require.Equal(t, orderID, first.ID)
	require.NotEmpty(t, first.PaymentURL)
	money, err := NewMoneyStore(journal)
	require.NoError(t, err)
	provider := checkout.provider.(*payment.ExactPlatega)
	require.NoError(t, money.CheckOrder(ctx, first.ID, userA, provider, nil))
	require.EqualValues(t, 1, sim.creates.Load(), "resume only reads the provider invoice")

	changed := intent
	changed.Amount++
	_, err = quotes.SelectSubscription(ctx, userA, "web", selection, "", changed)
	require.ErrorIs(t, err, orderdraft.ErrSelectionChanged)

	// A new draft with identical inputs never consumes or hides the previous invoice.
	intent.Key = uuid.NewString()
	next, err := quotes.SelectSubscription(ctx, userA, "web", selection, "", intent)
	require.NoError(t, err)
	require.NotEqual(t, first.ID, next.ID)
	current, err := reads.CurrentSubscription(ctx, userA)
	require.NoError(t, err)
	require.Equal(t, first.PaymentURL, current.PaymentURL)
	require.Equal(t, first.InvoiceExpiresAt, current.InvoiceExpiresAt)
	require.EqualValues(t, 1, sim.creates.Load())

	// The provider accepted the create, but the follow-up status lookup failed.
	// The URL is held in the journal until it can be verified after restart.
	sim.mu.Lock()
	sim.nextTransaction = uuid.NewString()
	sim.mu.Unlock()
	sim.mode.Store("lookup_failure")
	next, err = quotes.Open(ctx, userA, next.ID, next.Purchased.SnapshotHash)
	require.NoError(t, err)
	require.Equal(t, "unknown", next.Status)
	current, err = reads.CurrentSubscription(ctx, userA)
	require.NoError(t, err)
	require.Equal(t, first.ID, current.ID)
	restart, err := NewAttemptJournal(journal.drafts)
	require.NoError(t, err)
	money, err = NewMoneyStore(restart)
	require.NoError(t, err)
	sim.mode.Store("success")
	require.NoError(t, money.CheckOrder(ctx, next.ID, userA, provider, nil))
	current, err = reads.CurrentSubscription(ctx, userA)
	require.NoError(t, err)
	require.Equal(t, next.ID, current.ID)
	old, err := reads.Read(ctx, userA, first.ID)
	require.NoError(t, err)
	require.True(t, old.Superseded)
	require.Equal(t, "pending", old.Status)
	require.Empty(t, old.PaymentURL)
	require.EqualValues(t, 2, sim.creates.Load())
	canceler := &failingCheckoutCancellation{CheckoutTransport: provider}
	poll, err := VerifiedPaymentPoll(money, canceler, nil)
	require.NoError(t, err)
	attemptID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:first-public-checkout:"+first.ID)).String()
	oldAttempt, err := restart.Read(ctx, attemptID, userA)
	require.NoError(t, err)
	require.NoError(t, poll(ctx, oldAttempt))
	require.Equal(t, 1, canceler.calls)
	old, err = reads.Read(ctx, userA, first.ID)
	require.NoError(t, err)
	require.Equal(t, "pending", old.Status)
	require.True(t, old.Superseded)

	// Expiry removes only the payable link. A late authenticated payment still
	// reaches the financial journal and keeps the existing R1 duplicate policy.
	expiry := now.Add(time.Second)
	exec(t, db, `UPDATE payment_attempts SET invoice_expires_at=$2 WHERE order_id=$1`, next.ID, expiry)
	*now = expiry
	current, err = reads.CurrentSubscription(ctx, userA)
	require.NoError(t, err)
	require.Nil(t, current)
	sim.mode.Store("confirmed")
	require.NoError(t, money.CheckOrder(ctx, first.ID, userA, provider, nil))
	old, err = reads.Read(ctx, userA, first.ID)
	require.NoError(t, err)
	require.True(t, old.PaymentConfirmed)
	require.False(t, old.ActivationConfirmed)
	require.NoError(t, money.CheckOrder(ctx, next.ID, userA, provider, nil))
	require.NoError(t, money.CheckOrder(ctx, next.ID, userA, provider, nil))
	duplicate, err := reads.Read(ctx, userA, next.ID)
	require.NoError(t, err)
	require.True(t, duplicate.PaymentConfirmed)
	require.True(t, duplicate.RequiresReview)
	require.False(t, duplicate.ActivationConfirmed)

	period, err := allocator.AllocatePaid(ctx, first.ID, userA)
	require.NoError(t, err)
	b := boundary(period, *now)
	bad := b
	bad.Devices++
	_, err = allocator.ConfirmActivation(ctx, bad)
	require.Error(t, err)
	allocating, err := reads.Read(ctx, userA, first.ID)
	require.NoError(t, err)
	require.False(t, allocating.ActivationConfirmed)
	_, err = allocator.ConfirmActivation(ctx, b)
	require.NoError(t, err)
	fulfilled, err := reads.Read(ctx, userA, first.ID)
	require.NoError(t, err)
	require.True(t, fulfilled.ActivationConfirmed)
	require.Equal(t, "fulfilled", fulfilled.Status)
	events, jobs, rights := moneyCounts(t, db)
	require.Equal(t, 2, events)
	require.Equal(t, 2, jobs)
	require.Equal(t, 1, rights)
	current, err = reads.CurrentSubscription(ctx, userA)
	require.NoError(t, err)
	require.Nil(t, current)
}

func TestSubscriptionCheckoutSQLUpgradeKeepsPreviousInvoice(t *testing.T) {
	db, checkout, journal, command, _, _, _ := checkoutFixture(t, true)
	ctx := context.Background()
	invoice, err := checkout.Open(ctx, command)
	require.NoError(t, err)
	restoreLegacyCheckoutSchema(t, db, true)
	catalog, err := catalogHash(ctx, db)
	require.NoError(t, err)
	exec(t, db, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2`, preSubscriptionCheckoutFingerprint(), catalog)
	var role string
	require.NoError(t, db.QueryRow(`SELECT current_user`).Scan(&role))
	require.NoError(t, UpgradeActivePaymentAttemptFence(ctx, db, role))
	require.NoError(t, VerifyCurrent(ctx, db))
	saved, err := journal.Read(ctx, command.ID, command.OwnerID)
	require.NoError(t, err)
	require.Equal(t, invoice.ExternalTx, saved.ExternalTx)
	require.Equal(t, invoice.PayURL, saved.payURL)
	require.False(t, saved.SupersededAt.Valid)
}
