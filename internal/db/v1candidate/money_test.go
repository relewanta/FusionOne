package v1candidate

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/payment"
)

func moneyFixture(t *testing.T) (*sql.DB, *MoneyStore, *payment.ExactPlatega, AttemptCommand, *checkoutSimulator, *time.Time, ServerPaidTime) {
	t.Helper()
	db, checkout, j, c, sim, _, now := checkoutFixture(t, true)
	_, err := checkout.Open(context.Background(), c)
	require.NoError(t, err)
	store, err := NewMoneyStore(j)
	require.NoError(t, err)
	provider := checkout.provider.(*payment.ExactPlatega)
	sim.mode.Store("confirmed")
	paid := now.Add(time.Second)
	*now = now.Add(5 * time.Second)
	return db, store, provider, c, sim, now, ServerPaidTime{Provider: "platega", Merchant: checkoutMerchant, Transaction: checkoutTx, Reference: "fixture_verified_provider_paid_time", PaidAt: paid, Known: true}
}
func webhookFixture(t *testing.T, provider *payment.ExactPlatega, sim *checkoutSimulator, amount json.Number) payment.AuthenticatedWebhook {
	t.Helper()
	sim.mu.Lock()
	payload := sim.payload
	sim.mu.Unlock()
	raw, err := json.Marshal(map[string]any{"id": checkoutTx, "status": "CONFIRMED", "amount": amount, "currency": "RUB", "paymentMethod": 2, "payload": payload})
	require.NoError(t, err)
	req := httptest.NewRequest("POST", "https://fusion.example.test/callback", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-MerchantId", checkoutMerchant)
	req.Header.Set("X-Secret", "synthetic-secret-only")
	proof, err := provider.DecodeWebhook(req)
	require.NoError(t, err)
	return proof
}
func verifiedMoney(t *testing.T, m *MoneyStore, provider *payment.ExactPlatega, c AttemptCommand) payment.ExactStatus {
	t.Helper()
	a, err := m.journal.Read(context.Background(), c.ID, c.OwnerID)
	require.NoError(t, err)
	status, err := provider.Lookup(context.Background(), exactAttemptContext(a), checkoutTx)
	require.NoError(t, err)
	return status
}
func moneyCounts(t *testing.T, db *sql.DB) (int, int, int) {
	t.Helper()
	var events, jobs, rights int
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM financial_events),(SELECT count(*) FROM fulfillment_jobs),(SELECT count(*) FROM access_periods)`).Scan(&events, &jobs, &rights))
	return events, jobs, rights
}

func twoOrderPendingInvoiceFixture(t *testing.T, secondDevices int64) (*sql.DB, *MoneyStore, *payment.ExactPlatega, AttemptCommand, AttemptCommand, *checkoutSimulator, *time.Time) {
	t.Helper()
	ctx := context.Background()
	db, checkout, journal, first, sim, _, now := checkoutFixtureScopeMerchant(t, true, "synthetic", "90000000-0000-4000-8000-000000000003")
	_, err := checkout.Open(ctx, first)
	require.NoError(t, err)
	money, err := NewMoneyStore(journal)
	require.NoError(t, err)
	provider := checkout.provider.(*payment.ExactPlatega)
	firstAttempt, err := journal.Read(ctx, first.ID, first.OwnerID)
	require.NoError(t, err)
	sim.mode.Store("CANCELED")
	canceled, err := provider.Lookup(ctx, exactAttemptContext(firstAttempt), firstAttempt.ExternalTx)
	require.NoError(t, err)
	_, err = money.RecordVerified(ctx, canceled, ServerPaidTime{})
	require.NoError(t, err)
	*now = now.Add(time.Second)
	saved, err := journal.drafts.Read(ctx, first.OrderID, first.OwnerID)
	require.NoError(t, err)
	snapshot := saved.Quote.Snapshot()
	second, err := journal.drafts.CreateOrdinary(ctx, DraftCommand{
		ID: id(21), OwnerID: first.OwnerID, OfferID: snapshot.Terms.OfferID,
		SelectedTermsHash: snapshot.TermsHash, Channel: "web", Devices: secondDevices,
	})
	require.NoError(t, err)
	secondAttempt := AttemptCommand{ID: id(31), OrderID: second.ID, OwnerID: first.OwnerID, Provider: first.Provider, Merchant: first.Merchant, SnapshotHash: second.Quote.Hash()}
	sim.nextTransaction = id(97)
	sim.mode.Store("pending")
	_, err = checkout.Open(ctx, secondAttempt)
	require.NoError(t, err)
	return db, money, provider, first, secondAttempt, sim, now
}

func TestMoneySQLSyntheticCancellationClosesExistingAttempt(t *testing.T) {
	db, money, provider, command, sim, now, timing := moneyFixture(t)
	*now = now.Add(time.Hour)
	sim.mode.Store("CANCELED")
	proof := verifiedMoney(t, money, provider, command)
	require.True(t, proof.IsSyntheticCancellation())

	errs := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := money.RecordVerified(t.Context(), proof, ServerPaidTime{})
			errs <- err
		}()
	}
	for range 2 {
		require.NoError(t, <-errs)
	}
	attempt, err := money.journal.Read(t.Context(), command.ID, command.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "terminal", attempt.State)
	require.Equal(t, "synthetic_canceled", attempt.ProviderStatus)
	require.Equal(t, checkoutTx, attempt.ExternalTx)
	var orderStatus string
	require.NoError(t, db.QueryRow(`SELECT status FROM orders WHERE id=$1`, command.OrderID).Scan(&orderStatus))
	require.Equal(t, "cancelled", orderStatus)
	events, jobs, rights := moneyCounts(t, db)
	require.Zero(t, events)
	require.Zero(t, jobs)
	require.Zero(t, rights)
	require.EqualValues(t, 1, sim.creates.Load())

	// A contradictory later confirmation retains financial evidence but may
	// not silently grant access following a verified terminal cancellation.
	sim.mode.Store("confirmed")
	result, err := money.RecordVerified(t.Context(), verifiedMoney(t, money, provider, command), timing)
	require.NoError(t, err)
	require.NotEmpty(t, result.EventID)
	require.Equal(t, "resolution_required", result.JobState)
}

func TestMoneyUserCheckLooksUpSavedInvoiceAndNeverCreatesAnother(t *testing.T) {
	db, money, provider, command, sim, _, timing := moneyFixture(t)
	creates := sim.creates.Load()
	paidTime := func(context.Context, payment.ExactStatus) (ServerPaidTime, error) { return timing, nil }
	require.NoError(t, money.CheckOrder(t.Context(), command.OrderID, command.OwnerID, provider, paidTime))
	require.Equal(t, creates, sim.creates.Load())
	events, jobs, rights := moneyCounts(t, db)
	require.Equal(t, 1, events)
	require.Equal(t, 1, jobs)
	require.Zero(t, rights)
	// Rechecking the same provider transaction is safe and does not create a
	// second paid event or fulfillment job.
	require.NoError(t, money.CheckOrder(t.Context(), command.OrderID, command.OwnerID, provider, paidTime))
	events, jobs, rights = moneyCounts(t, db)
	require.Equal(t, 1, events)
	require.Equal(t, 1, jobs)
	require.Zero(t, rights)
}

func TestLateMatchingPaymentWinsOnceAndLeavesNewInvoiceForResolution(t *testing.T) {
	db, money, provider, oldOrder, newOrder, sim, now := twoOrderPendingInvoiceFixture(t, 4)
	ctx := context.Background()
	oldAttempt, err := money.journal.Read(ctx, oldOrder.ID, oldOrder.OwnerID)
	require.NoError(t, err)
	newAttempt, err := money.journal.Read(ctx, newOrder.ID, newOrder.OwnerID)
	require.NoError(t, err)
	sim.mode.Store("confirmed")
	oldPaid, err := provider.Lookup(ctx, exactAttemptContext(oldAttempt), oldAttempt.ExternalTx)
	require.NoError(t, err)
	oldTiming := ServerPaidTime{Provider: "platega", Merchant: oldOrder.Merchant, Transaction: oldAttempt.ExternalTx, Reference: "fixture_late_old_payment", PaidAt: now.Add(time.Second), Known: true}
	result, err := money.RecordVerified(ctx, oldPaid, oldTiming)
	require.NoError(t, err)
	require.Equal(t, "pending", result.JobState)
	var status string
	require.NoError(t, db.QueryRow(`SELECT status FROM orders WHERE id=$1`, newOrder.OrderID).Scan(&status))
	require.Equal(t, "resolution_required", status)

	newPaid, err := provider.Lookup(ctx, exactAttemptContext(newAttempt), newAttempt.ExternalTx)
	require.NoError(t, err)
	newTiming := ServerPaidTime{Provider: "platega", Merchant: newOrder.Merchant, Transaction: newAttempt.ExternalTx, Reference: "fixture_late_new_payment", PaidAt: now.Add(2 * time.Second), Known: true}
	result, err = money.RecordVerified(ctx, newPaid, newTiming)
	require.NoError(t, err)
	require.Equal(t, "resolution_required", result.JobState)
	var pending, review, paidEvents int
	require.NoError(t, db.QueryRow(`SELECT count(*) FILTER(WHERE state='pending'),count(*) FILTER(WHERE state='resolution_required') FROM fulfillment_jobs`).Scan(&pending, &review))
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM financial_events WHERE kind='paid'`).Scan(&paidEvents))
	require.Equal(t, 1, pending, "the matching logical purchase gets one fulfillment")
	require.Equal(t, 1, review, "the duplicate payment stays available for refund/review")
	require.Equal(t, 2, paidEvents)
	var cases int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM payment_inbox WHERE state='resolution_required'`).Scan(&cases))
	require.Equal(t, 1, cases)
}

func TestLatePaymentWithDifferentNewerPurchaseIsReviewAndLeavesNewInvoiceAlone(t *testing.T) {
	db, money, provider, oldOrder, newOrder, sim, now := twoOrderPendingInvoiceFixture(t, 6)
	ctx := context.Background()
	oldAttempt, err := money.journal.Read(ctx, oldOrder.ID, oldOrder.OwnerID)
	require.NoError(t, err)
	sim.mode.Store("confirmed")
	oldPaid, err := provider.Lookup(ctx, exactAttemptContext(oldAttempt), oldAttempt.ExternalTx)
	require.NoError(t, err)
	timing := ServerPaidTime{Provider: "platega", Merchant: oldOrder.Merchant, Transaction: oldAttempt.ExternalTx, Reference: "fixture_different_terms_late_payment", PaidAt: now.Add(time.Second), Known: true}
	result, err := money.RecordVerified(ctx, oldPaid, timing)
	require.NoError(t, err)
	require.Equal(t, "resolution_required", result.JobState)
	var oldStatus, newStatus string
	require.NoError(t, db.QueryRow(`SELECT status FROM orders WHERE id=$1`, oldOrder.OrderID).Scan(&oldStatus))
	require.NoError(t, db.QueryRow(`SELECT status FROM orders WHERE id=$1`, newOrder.OrderID).Scan(&newStatus))
	require.Equal(t, "resolution_required", oldStatus)
	require.Equal(t, "pending", newStatus, "the newer invoice remains untouched")
	var state string
	require.NoError(t, db.QueryRow(`SELECT state FROM fulfillment_jobs WHERE order_id=$1`, oldOrder.OrderID).Scan(&state))
	require.Equal(t, "resolution_required", state)
}

func TestOlderPaymentAfterNewerPaidOrderIsNotAppliedTwice(t *testing.T) {
	db, money, provider, oldOrder, newOrder, sim, now := twoOrderPendingInvoiceFixture(t, 4)
	ctx := context.Background()
	oldAttempt, err := money.journal.Read(ctx, oldOrder.ID, oldOrder.OwnerID)
	require.NoError(t, err)
	newAttempt, err := money.journal.Read(ctx, newOrder.ID, newOrder.OwnerID)
	require.NoError(t, err)
	sim.mode.Store("confirmed")
	newPaid, err := provider.Lookup(ctx, exactAttemptContext(newAttempt), newAttempt.ExternalTx)
	require.NoError(t, err)
	newTiming := ServerPaidTime{Provider: "platega", Merchant: newOrder.Merchant, Transaction: newAttempt.ExternalTx, Reference: "fixture_new_payment_first", PaidAt: now.Add(time.Second), Known: true}
	result, err := money.RecordVerified(ctx, newPaid, newTiming)
	require.NoError(t, err)
	require.Equal(t, "pending", result.JobState)
	oldPaid, err := provider.Lookup(ctx, exactAttemptContext(oldAttempt), oldAttempt.ExternalTx)
	require.NoError(t, err)
	oldTiming := ServerPaidTime{Provider: "platega", Merchant: oldOrder.Merchant, Transaction: oldAttempt.ExternalTx, Reference: "fixture_old_payment_after_new", PaidAt: now.Add(2 * time.Second), Known: true}
	result, err = money.RecordVerified(ctx, oldPaid, oldTiming)
	require.NoError(t, err)
	require.Equal(t, "resolution_required", result.JobState)
	var pending, review int
	require.NoError(t, db.QueryRow(`SELECT count(*) FILTER(WHERE state='pending'),count(*) FILTER(WHERE state='resolution_required') FROM fulfillment_jobs`).Scan(&pending, &review))
	require.Equal(t, 1, pending)
	require.Equal(t, 1, review)
}

func TestMoneySQLProviderCancellationReleasesRetryAndAcceptsLateConfirmation(t *testing.T) {
	// This test uses an in-process simulator; a production capability label
	// would falsely claim live merchant evidence and make Ready reject it.
	db, checkout, journal, command, sim, _, now := checkoutFixtureScopeMerchant(t, true, "synthetic", "90000000-0000-4000-8000-000000000003")
	_, err := checkout.Open(context.Background(), command)
	require.NoError(t, err)
	store, err := NewMoneyStore(journal)
	require.NoError(t, err)
	provider := checkout.provider.(*payment.ExactPlatega)

	sim.mode.Store("CANCELED")
	canceled := verifiedMoney(t, store, provider, command)
	require.False(t, canceled.IsSyntheticCancellation())
	errCh := make(chan error, 2)
	for range 2 {
		go func() {
			_, recordErr := store.RecordVerified(t.Context(), canceled, ServerPaidTime{})
			errCh <- recordErr
		}()
	}
	require.NoError(t, <-errCh)
	require.NoError(t, <-errCh, "duplicate exact cancellation is idempotent")
	attempt, err := journal.Read(t.Context(), command.ID, command.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "terminal", attempt.State)
	require.Equal(t, "provider_canceled", attempt.ProviderStatus)
	require.Equal(t, checkoutTx, attempt.ExternalTx)
	var reconcileAfter time.Time
	require.NoError(t, db.QueryRow(`SELECT reconcile_after FROM payment_attempts WHERE id=$1`, command.ID).Scan(&reconcileAfter))
	require.False(t, reconcileAfter.Before(now.Add(24*time.Hour)), "repeated cancellation keeps late-confirm polling at low frequency")
	var orderStatus string
	require.NoError(t, db.QueryRow(`SELECT status FROM orders WHERE id=$1`, command.OrderID).Scan(&orderStatus))
	require.Equal(t, "cancelled", orderStatus)
	var unresolved int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM payment_attempts WHERE user_id=$1 AND state IN ('creating','unknown','pending')`, command.OwnerID).Scan(&unresolved))
	require.Zero(t, unresolved, "verified cancellation releases account checkout fence")
	catalogReader, err := NewCatalogReader(t.Context(), db)
	require.NoError(t, err)
	terms, err := catalogReader.Select(t.Context(), id(2))
	require.NoError(t, err)
	retryDraft, err := journal.drafts.CreateOrdinary(t.Context(), DraftCommand{ID: id(31), OwnerID: command.OwnerID, OfferID: id(2), SelectedTermsHash: terms.Hash(), Channel: "web", Devices: 4})
	require.NoError(t, err)
	retry := AttemptCommand{ID: id(32), OrderID: retryDraft.ID, OwnerID: command.OwnerID, Provider: command.Provider, Merchant: command.Merchant, SnapshotHash: retryDraft.Quote.Hash()}
	_, err = journal.Claim(t.Context(), retry)
	require.NoError(t, err, "a new checkout attempt can be claimed after verified cancellation")
	events, jobs, rights := moneyCounts(t, db)
	require.Zero(t, events)
	require.Zero(t, jobs)
	require.Zero(t, rights)

	// The PSP documents that a canceled transaction can later confirm. Poll the
	// same immutable transaction after its low-frequency reconciliation delay.
	*now = now.Add(24*time.Hour + time.Second)
	sim.mode.Store("confirmed")
	timing := ServerPaidTime{Provider: "platega", Merchant: checkoutMerchant, Transaction: checkoutTx, Reference: "fixture_verified_provider_paid_time", PaidAt: now.Add(-time.Second), Known: true}
	poll, err := VerifiedPaymentPoll(store, provider, func(context.Context, payment.ExactStatus) (ServerPaidTime, error) { return timing, nil })
	require.NoError(t, err)
	reconciler, err := NewPaymentReconciler(journal, command.Provider, command.Merchant, paymentPollFixturePolicy(), poll)
	require.NoError(t, err)
	paymentPollFixtureClock(reconciler, now)
	report, err := reconciler.Run(t.Context())
	require.NoError(t, err)
	require.Equal(t, 1, report.Polled)
	require.Zero(t, report.Failed)
	events, jobs, rights = moneyCounts(t, db)
	require.Equal(t, 1, events)
	require.Equal(t, 1, jobs)
	require.Zero(t, rights)
	var sourceOrder string
	require.NoError(t, db.QueryRow(`SELECT order_id FROM financial_events WHERE kind='paid'`).Scan(&sourceOrder))
	require.Equal(t, command.OrderID, sourceOrder, "late payment remains bound to the original order")
	require.NoError(t, poll(t.Context(), attempt))
	events, jobs, rights = moneyCounts(t, db)
	require.Equal(t, 1, events, "duplicate confirmation cannot double post")
	require.Equal(t, 1, jobs)
}

func TestMoneySQLRefundWebhookDetailsAreDurableWithoutFinancialEvent(t *testing.T) {
	db, store, provider, command, sim, _, _ := moneyFixture(t)
	sim.mu.Lock()
	payload := sim.payload
	sim.mu.Unlock()
	raw, err := json.Marshal(map[string]any{"id": checkoutTx, "status": "CHARGEBACKED", "amount": json.Number("2.04"), "currency": "RUB", "paymentMethod": 2, "payload": payload, "refundId": checkoutMerchant, "refundAmount": json.Number("2.05"), "refundStatus": "Succeeded"})
	require.NoError(t, err)
	r := httptest.NewRequest("POST", "https://fusion.example.test/callback", bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-MerchantId", checkoutMerchant)
	r.Header.Set("X-Secret", "synthetic-secret-only")
	proof, err := provider.DecodeWebhook(r)
	require.NoError(t, err)
	ids := make(chan string, 2)
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, e := store.RecordWebhook(context.Background(), proof)
			ids <- id
			errs <- e
		}()
	}
	wg.Wait()
	close(ids)
	close(errs)
	for e := range errs {
		require.NoError(t, e)
	}
	var id string
	for v := range ids {
		if id == "" {
			id = v
		} else {
			require.Equal(t, id, v)
		}
	}
	var attempt, refundID, refundStatus string
	var amount int64
	require.NoError(t, db.QueryRow(`SELECT binding->>'attempt_id',binding->'refund_observation'->>'id',binding->'refund_observation'->>'status',(binding->'refund_observation'->>'amount_minor')::bigint FROM payment_inbox WHERE id=$1`, id).Scan(&attempt, &refundID, &refundStatus, &amount))
	require.Equal(t, command.ID, attempt)
	require.Equal(t, checkoutMerchant, refundID)
	require.Equal(t, "Succeeded", refundStatus)
	require.EqualValues(t, 205, amount, "an incompatible observed amount is retained for resolution")
	_, err = store.ProcessInbox(context.Background(), id, provider, nil)
	require.ErrorIs(t, err, ErrMoneyResolution, "a contradictory provider status must not discard refund observation")
	sim.mode.Store("refunded")
	_, err = store.ProcessInbox(context.Background(), id, provider, nil)
	require.NoError(t, err)
	var state, reason string
	require.NoError(t, db.QueryRow(`SELECT state,safe_error FROM payment_inbox WHERE id=$1`, id).Scan(&state, &reason))
	require.Equal(t, "resolution_required", state)
	require.Equal(t, "refund_confirmation_required", reason)
	events, jobs, rights := moneyCounts(t, db)
	require.Zero(t, events)
	require.Zero(t, jobs)
	require.Zero(t, rights)
}
func TestMoneySQLWebhookMissingTimeThenOneEventAndJob(t *testing.T) {
	db, m, provider, c, sim, now, timing := moneyFixture(t)
	ctx := context.Background()
	callback := webhookFixture(t, provider, sim, json.Number("2.04"))
	received := *now
	id, err := m.RecordWebhook(ctx, callback)
	require.NoError(t, err)
	again, err := m.RecordWebhook(ctx, callback)
	require.NoError(t, err)
	require.Equal(t, id, again)
	*now = now.Add(5 * time.Second)
	confirmed := *now
	result, err := m.ProcessInbox(ctx, id, provider, func(context.Context, payment.ExactStatus) (ServerPaidTime, error) {
		return ServerPaidTime{}, errors.New("fixture optional timestamp unavailable")
	})
	require.NoError(t, err)
	require.NotEmpty(t, result.EventID)
	require.Equal(t, "pending", result.JobState)
	events, jobs, rights := moneyCounts(t, db)
	require.Equal(t, 1, events)
	require.Equal(t, 1, jobs)
	require.Zero(t, rights)
	var paidAt sql.NullTime
	var receivedAt, confirmedAt time.Time
	require.NoError(t, db.QueryRow(`SELECT provider_paid_at,received_at,payment_confirmed_at FROM financial_events WHERE id=$1`, result.EventID).Scan(&paidAt, &receivedAt, &confirmedAt))
	require.False(t, paidAt.Valid)
	require.True(t, receivedAt.Equal(received))
	require.True(t, confirmedAt.Equal(confirmed))
	*now = now.Add(5 * time.Second)
	replay, err := m.ProcessInbox(ctx, id, provider, nil)
	require.NoError(t, err)
	require.True(t, replay.Duplicate)
	require.Equal(t, result.EventID, replay.EventID)
	status := verifiedMoney(t, m, provider, c)
	replay, err = m.RecordVerified(ctx, status, timing)
	require.NoError(t, err)
	require.True(t, replay.Duplicate)
	require.Equal(t, result.EventID, replay.EventID)
	require.NoError(t, db.QueryRow(`SELECT provider_paid_at,payment_confirmed_at FROM financial_events WHERE id=$1`, result.EventID).Scan(&paidAt, &confirmedAt))
	require.False(t, paidAt.Valid)
	require.True(t, confirmedAt.Equal(confirmed))
}

func TestMoneySQLInvalidOptionalTimeDoesNotBlockVerifiedMoney(t *testing.T) {
	db, money, provider, command, _, _, timing := moneyFixture(t)
	timing.Merchant = id(999999)
	result, err := money.RecordVerified(t.Context(), verifiedMoney(t, money, provider, command), timing)
	require.NoError(t, err)
	var providerPaid sql.NullTime
	var confirmed time.Time
	require.NoError(t, db.QueryRow(`SELECT provider_paid_at,payment_confirmed_at FROM financial_events WHERE id=$1`, result.EventID).Scan(&providerPaid, &confirmed))
	require.False(t, providerPaid.Valid)
	require.False(t, confirmed.IsZero())
}
func TestMoneySQLConcurrentWebhookPollAndReplay(t *testing.T) {
	db, m, provider, c, sim, _, timing := moneyFixture(t)
	ctx := context.Background()
	callback := webhookFixture(t, provider, sim, json.Number("2.04"))
	id, err := m.RecordWebhook(ctx, callback)
	require.NoError(t, err)
	proof := verifiedMoney(t, m, provider, c)
	var wg sync.WaitGroup
	ids := make(chan string, 4)
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); r, e := m.RecordVerified(ctx, proof, timing); ids <- r.EventID; errs <- e }()
	}
	wg.Wait()
	close(ids)
	close(errs)
	for e := range errs {
		require.NoError(t, e)
	}
	event := ""
	for v := range ids {
		if event == "" {
			event = v
		}
		require.Equal(t, event, v)
	}
	r, err := m.ProcessInbox(ctx, id, provider, func(context.Context, payment.ExactStatus) (ServerPaidTime, error) { return timing, nil })
	require.NoError(t, err)
	require.True(t, r.Duplicate)
	require.Equal(t, event, r.EventID)
	events, jobs, rights := moneyCounts(t, db)
	require.Equal(t, 1, events)
	require.Equal(t, 1, jobs)
	require.Zero(t, rights)
	reject(t, db, `UPDATE financial_events SET amount_minor=amount_minor+1 WHERE id=$1`, event)
	reject(t, db, `DELETE FROM fulfillment_jobs WHERE order_id=$1`, c.OrderID)
}
func TestMoneySQLMismatchedCallbackAndUnverifiedProofNeverGrant(t *testing.T) {
	db, m, provider, _, sim, _, _ := moneyFixture(t)
	ctx := context.Background()
	id, err := m.RecordWebhook(ctx, webhookFixture(t, provider, sim, json.Number("2.05")))
	require.NoError(t, err)
	before := sim.lookups.Load()
	_, err = m.ProcessInbox(ctx, id, provider, nil)
	require.ErrorIs(t, err, ErrMoneyResolution)
	require.Equal(t, before, sim.lookups.Load())
	var noProof payment.ExactStatus
	_, err = m.RecordVerified(ctx, noProof, ServerPaidTime{})
	require.Error(t, err)
	var noCallback payment.AuthenticatedWebhook
	_, err = m.RecordWebhook(ctx, noCallback)
	require.Error(t, err)
	events, jobs, rights := moneyCounts(t, db)
	require.Zero(t, events)
	require.Zero(t, jobs)
	require.Zero(t, rights)
}
func TestMoneySQLPendingRefundedAndLatePaymentPreserveFacts(t *testing.T) {
	db, m, provider, c, sim, _, timing := moneyFixture(t)
	ctx := context.Background()
	proof := verifiedMoney(t, m, provider, c)
	// Already received money is not discarded because quote expired/account was
	// disabled later. Allocation will still honor security state independently.
	exec(t, db, `UPDATE users SET access_state='banned',disabled_reason='fixture',revision=revision+1 WHERE id=$1`, c.OwnerID)
	exec(t, db, `UPDATE orders SET status='expired' WHERE id=$1`, c.OrderID)
	r, err := m.RecordVerified(ctx, proof, timing)
	require.NoError(t, err)
	require.NotEmpty(t, r.EventID)
	var access, order string
	require.NoError(t, db.QueryRow(`SELECT access_state FROM users WHERE id=$1`, c.OwnerID).Scan(&access))
	require.Equal(t, "banned", access)
	sim.mode.Store("success")
	pending := verifiedMoney(t, m, provider, c)
	_, err = m.RecordVerified(ctx, pending, ServerPaidTime{})
	require.NoError(t, err)
	require.NoError(t, db.QueryRow(`SELECT status FROM orders WHERE id=$1`, c.OrderID).Scan(&order))
	require.Equal(t, "paid", order)
	exec(t, db, `UPDATE orders SET status='refunded' WHERE id=$1`, c.OrderID)
	_, err = m.RecordVerified(ctx, pending, ServerPaidTime{})
	require.NoError(t, err)
	_, err = m.RecordVerified(ctx, proof, timing)
	require.NoError(t, err)
	require.NoError(t, db.QueryRow(`SELECT status FROM orders WHERE id=$1`, c.OrderID).Scan(&order))
	require.Equal(t, "refunded", order)
	changed := timing
	changed.PaidAt = changed.PaidAt.Add(time.Second)
	_, err = m.RecordVerified(ctx, proof, changed)
	require.ErrorIs(t, err, ErrMoneyResolution)
	events, jobs, rights := moneyCounts(t, db)
	require.Equal(t, 1, events)
	require.Equal(t, 1, jobs)
	require.Zero(t, rights)
}

func TestMoneySQLLocalWaitExpiryPendingThenLateConfirmed(t *testing.T) {
	db, m, provider, c, sim, now, timing := moneyFixture(t)
	ctx := context.Background()
	a, err := m.journal.Read(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	*now = a.Prepared.UnverifiedServerContext().ValidUntil.Add(4 * time.Hour)
	sim.mode.Store("success") // merchant still returns PENDING, no expiresIn
	pending := verifiedMoney(t, m, provider, c)
	require.Equal(t, "PENDING", pending.State())
	_, err = m.RecordVerified(ctx, pending, ServerPaidTime{})
	require.NoError(t, err)
	require.ErrorIs(t, m.journal.checkApplicability(ctx, c, false), orderdraft.ErrExpired)
	newAttempt := c
	newAttempt.ID = id(99991)
	_, err = m.journal.Claim(ctx, newAttempt)
	require.ErrorIs(t, err, ErrActivePurchase, "local timeout is not no-charge proof")
	events, jobs, rights := moneyCounts(t, db)
	require.Zero(t, events)
	require.Zero(t, jobs)
	require.Zero(t, rights)
	sim.mode.Store("confirmed")
	paid := verifiedMoney(t, m, provider, c)
	first, err := m.RecordVerified(ctx, paid, ServerPaidTime{})
	require.NoError(t, err)
	timing.PaidAt = now.Add(-time.Second)
	first, err = m.RecordVerified(ctx, paid, timing)
	require.NoError(t, err)
	for range 2 {
		again, err := m.RecordVerified(ctx, paid, timing)
		require.NoError(t, err)
		require.Equal(t, first.EventID, again.EventID)
	}
	events, jobs, rights = moneyCounts(t, db)
	require.Equal(t, 1, events)
	require.Equal(t, 1, jobs)
	require.Zero(t, rights, "recording paid does not grant rights directly")
	require.EqualValues(t, 1, sim.creates.Load())
	var stored string
	require.NoError(t, db.QueryRow(`SELECT status FROM orders WHERE id=$1`, c.OrderID).Scan(&stored))
	require.Equal(t, "paid", stored)
}
func TestMoneySQLJobFailureRollsBackFinancialEvent(t *testing.T) {
	db, m, provider, c, _, _, timing := moneyFixture(t)
	ctx := context.Background()
	proof := verifiedMoney(t, m, provider, c)
	exec(t, db, `CREATE FUNCTION fixture_fail_fulfillment() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture insert failure'; END $$;CREATE TRIGGER fixture_money_failure BEFORE INSERT ON fulfillment_jobs FOR EACH ROW EXECUTE FUNCTION fixture_fail_fulfillment()`)
	_, err := m.RecordVerified(ctx, proof, timing)
	require.Error(t, err)
	events, jobs, rights := moneyCounts(t, db)
	require.Zero(t, events)
	require.Zero(t, jobs)
	require.Zero(t, rights)
	var observations int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM payment_inbox`).Scan(&observations))
	require.Equal(t, 1, observations, "authenticated evidence survives rollback")
	exec(t, db, `DROP TRIGGER fixture_money_failure ON fulfillment_jobs;DROP FUNCTION fixture_fail_fulfillment()`)
	require.NoError(t, Verify(ctx, db, Fingerprint()))
	r, err := m.RecordVerified(ctx, proof, timing)
	require.NoError(t, err)
	require.NotEmpty(t, r.EventID)
	events, jobs, _ = moneyCounts(t, db)
	require.Equal(t, 1, events)
	require.Equal(t, 1, jobs)
}

func TestMoneySQLUnknownCreateRecoveredByAuthenticatedReference(t *testing.T) {
	db, checkout, j, c, sim, _, now := checkoutFixture(t, true)
	ctx := context.Background()
	created := *now
	sim.mode.Store("lost_response")
	_, err := checkout.Open(ctx, c)
	require.ErrorIs(t, err, ErrAttemptResolution)
	original, err := j.Read(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	require.Empty(t, original.ExternalTx)
	m, err := NewMoneyStore(j)
	require.NoError(t, err)
	provider := checkout.provider.(*payment.ExactPlatega)
	sim.mode.Store("confirmed")
	*now = now.Add(5 * time.Second)
	inbox, err := m.RecordWebhook(ctx, webhookFixture(t, provider, sim, json.Number("2.04")))
	require.NoError(t, err)
	result, err := m.ProcessInbox(ctx, inbox, provider, func(context.Context, payment.ExactStatus) (ServerPaidTime, error) {
		return ServerPaidTime{Provider: "platega", Merchant: checkoutMerchant, Transaction: checkoutTx, PaidAt: created.Add(time.Second), Reference: "fixture_verified_registry_time", Known: true}, nil
	})
	require.NoError(t, err)
	require.NotEmpty(t, result.EventID)
	saved, err := j.Read(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "terminal", saved.State)
	require.Equal(t, checkoutTx, saved.ExternalTx)
	require.Equal(t, int32(1), sim.creates.Load())
	events, jobs, rights := moneyCounts(t, db)
	require.Equal(t, 1, events)
	require.Equal(t, 1, jobs)
	require.Zero(t, rights)
}
