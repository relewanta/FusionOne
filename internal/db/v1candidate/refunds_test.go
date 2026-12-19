package v1candidate

import (
	"context"
	"database/sql"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/payment"
)

type refundAuthorityFixture struct {
	provider  *payment.ExactPlatega
	revoked   atomic.Bool
	now       time.Time
	amount    int64
	external  string
	confirmed bool
}

func (a *refundAuthorityFixture) AuthorizeRefund(_ context.Context, _ *sql.Tx, p actor.Principal, now time.Time) error {
	if a.revoked.Load() {
		return actor.ErrForbidden
	}
	return (&salesFixtureAuthority{}).AuthorizeSales(context.Background(), nil, p, now)
}
func (a *refundAuthorityFixture) VerifyRefund(_ context.Context, p AttemptRecord, reference string) (RefundFact, error) {
	return RefundFact{Provider: p.Provider, Merchant: p.Merchant, OrderID: p.OrderID, OwnerID: p.OwnerID, Transaction: p.ExternalTx, ExternalRef: a.external, Reference: reference, Currency: "RUB", AmountMinor: a.amount, CompletedAt: a.now, Confirmed: a.confirmed}, nil
}
func refundFixture(t *testing.T) (*sql.DB, *RefundStore, RefundRequestCommand, *refundAuthorityFixture, context.Context, *MoneyStore, ServerPaidTime) {
	t.Helper()
	db, m, provider, c, _, now, timing := moneyFixture(t)
	// moneyFixture has a verified paid simulator lookup but intentionally leaves
	// recording to its caller, just like the original money tests.
	status := verifiedMoney(t, m, provider, c)
	_, err := m.RecordVerified(context.Background(), status, timing)
	require.NoError(t, err)
	auth := &refundAuthorityFixture{provider: provider, now: now.Add(-time.Second), amount: 100, external: "fixture_external_refund_1", confirmed: true}
	store, err := NewRefundStore(m.journal, auth)
	require.NoError(t, err)
	return db, store, RefundRequestCommand{id(9700), "owner_request", "fixture_request_reference", c, 100}, auth, salesOwner(*now), m, timing
}
func refundCommand(c RefundRequestCommand, n int) RefundConfirmCommand {
	return RefundConfirmCommand{id(n), c.ID, "owner_confirmation", "fixture_confirmation", c.Attempt}
}

func TestRefundSQLMissingProviderTimePreservesFirstConfirmation(t *testing.T) {
	db, store, request, authority, owner, _, _ := refundFixture(t)
	authority.now = time.Time{}
	command := refundCommand(request, 9790)
	result, err := store.Confirm(owner, command)
	require.ErrorIs(t, err, ErrRefundResolution)
	require.NotEmpty(t, result.ObservationID)
	var first time.Time
	require.NoError(t, db.QueryRow(`SELECT occurred_at FROM admin_audit WHERE id=$1`, result.ObservationID).Scan(&first))
	clock := store.journal.drafts.now
	store.journal.drafts.now = func() time.Time { return first.Add(-time.Microsecond) }
	_, err = store.Confirm(owner, command)
	require.ErrorIs(t, err, ErrRefundProof, "a clock rollback cannot create a future confirmation")
	store.journal.drafts.now = clock
	_, err = store.Request(owner, request)
	require.NoError(t, err)
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := store.Confirm(owner, command); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	var provider, legacy, confirmed sql.NullTime
	var count int
	require.NoError(t, db.QueryRow(`SELECT paid_at,provider_refunded_at,refund_confirmed_at FROM financial_events WHERE kind='refund'`).Scan(&legacy, &provider, &confirmed))
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM financial_events WHERE kind='refund'`).Scan(&count))
	require.Equal(t, 1, count)
	require.False(t, legacy.Valid)
	require.False(t, provider.Valid)
	require.True(t, confirmed.Valid)
	require.True(t, first.Equal(confirmed.Time))
	current := first.UTC()
	allocator, err := NewPeriodAllocator(t.Context(), db, func() time.Time { return current }, nil, nil)
	require.NoError(t, err)
	finance, financeOwner, _ := financeFixture(t, db, store.journal.drafts, allocator, &current)
	view, err := finance.FinanceIncludingTest(financeOwner, current, current.Add(time.Microsecond))
	require.NoError(t, err)
	require.Equal(t, "100", view.ConfirmedRefundsMinor)
}
func TestRefundSQLRequestIsNotConfirmationAndNeedsCurrentOwner(t *testing.T) {
	db, s, c, auth, owner, _, _ := refundFixture(t)
	moderator := actor.WithContext(owner, actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "moderator", Role: "moderator"})
	_, err := s.Request(moderator, c)
	require.ErrorIs(t, err, actor.ErrForbidden)
	first, err := s.Request(owner, c)
	require.NoError(t, err)
	require.Equal(t, c.ID, first.RequestID)
	replay, err := s.Request(owner, c)
	require.NoError(t, err)
	require.True(t, replay.Duplicate)
	events, jobs, rights := moneyCounts(t, db)
	require.Equal(t, 1, events)
	require.Equal(t, 1, jobs)
	require.Zero(t, rights)
	auth.confirmed = false
	_, err = s.Confirm(owner, refundCommand(c, 9701))
	require.ErrorIs(t, err, ErrRefundProof)
	events, _, _ = moneyCounts(t, db)
	require.Equal(t, 1, events, "email/request is not a refunded payment")
	auth.confirmed = true
	providerTime := auth.now
	auth.now = providerTime.Add(time.Nanosecond)
	_, err = s.Confirm(owner, refundCommand(c, 9701))
	require.ErrorIs(t, err, ErrRefundProof, "provider time cannot be silently truncated")
	auth.now = providerTime
	auth.revoked.Store(true)
	_, err = s.Confirm(owner, refundCommand(c, 9701))
	require.ErrorIs(t, err, actor.ErrForbidden)
	changed := c
	changed.AmountMinor++
	_, err = s.Request(owner, changed)
	require.ErrorIs(t, err, actor.ErrForbidden)
	auth.revoked.Store(false)
	_, err = s.Request(owner, changed)
	require.ErrorIs(t, err, ErrResolutionConflict)
}
func TestRefundSQLConcurrentRequestsBoundPaidAndReplay(t *testing.T) {
	db, s, c, _, owner, _, _ := refundFixture(t)
	c.AmountMinor = 150
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := range 2 {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			command := c
			command.ID = id(9710 + n)
			_, err := s.Request(owner, command)
			results <- err
		}(i)
	}
	wg.Wait()
	close(results)
	successes, blocked := 0, 0
	for err := range results {
		if err == nil {
			successes++
		} else {
			require.ErrorIs(t, err, ErrRefundAmount)
			blocked++
		}
	}
	require.Equal(t, 1, successes)
	require.Equal(t, 1, blocked)
	var total int64
	require.NoError(t, db.QueryRow(`SELECT sum(amount_minor) FROM refund_requests`).Scan(&total))
	require.EqualValues(t, 150, total)
}
func TestRefundSQLConcurrentConfirmationOneEventAndPartialTotals(t *testing.T) {
	db, s, c, auth, owner, m, timing := refundFixture(t)
	_, err := s.Request(owner, c)
	require.NoError(t, err)
	confirm := refundCommand(c, 9720)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := s.Confirm(owner, confirm); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	result, err := s.Confirm(owner, confirm)
	require.NoError(t, err)
	require.True(t, result.Duplicate)
	var total int64
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*),sum(amount_minor) FROM financial_events WHERE kind='refund'`).Scan(&count, &total))
	require.Equal(t, 1, count)
	require.EqualValues(t, 100, total)
	// Same external operation under a new confirmation command still counts once.
	secondConfirm := confirm
	secondConfirm.ID = id(9721)
	_, err = s.Confirm(owner, secondConfirm)
	require.NoError(t, err)
	c.ID = id(9722)
	c.AmountMinor = 104
	_, err = s.Request(owner, c)
	require.NoError(t, err)
	auth.amount = 104
	auth.external = "fixture_external_refund_2"
	_, err = s.Confirm(owner, refundCommand(c, 9723))
	require.NoError(t, err)
	require.NoError(t, db.QueryRow(`SELECT count(*),sum(amount_minor) FROM financial_events WHERE kind='refund'`).Scan(&count, &total))
	require.Equal(t, 2, count)
	require.EqualValues(t, 204, total)
	c.ID = id(9724)
	c.AmountMinor = 1
	_, err = s.Request(owner, c)
	require.ErrorIs(t, err, ErrRefundAmount)
	statusProof := verifiedMoney(t, m, auth.provider, c.Attempt)
	_, err = m.RecordVerified(context.Background(), statusProof, timing)
	require.NoError(t, err)
	// No entitlement policy is needed to retain already confirmed external money.
	var status string
	require.NoError(t, db.QueryRow(`SELECT status FROM orders WHERE id=$1`, c.Attempt.OrderID).Scan(&status))
	require.Equal(t, "resolution_required", status)
	var rights int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM access_periods`).Scan(&rights))
	require.Zero(t, rights)
}
func TestRefundSQLExternalFactSurvivesUnmatchedRequestAndAtomicAuditFailure(t *testing.T) {
	db, s, c, _, owner, _, _ := refundFixture(t)
	confirm := refundCommand(c, 9730)
	confirm.RequestID = id(9799)
	observed, err := s.Confirm(owner, confirm)
	require.ErrorIs(t, err, ErrRefundResolution)
	require.NotEmpty(t, observed.ObservationID)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='refund_observed'`).Scan(&count))
	require.Equal(t, 1, count)
	_, err = s.Request(owner, c)
	require.NoError(t, err)
	exec(t, db, `CREATE FUNCTION fail_refund_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='refund_confirmed' THEN RAISE EXCEPTION 'fixture fault'; END IF; RETURN NEW; END $$;CREATE TRIGGER fail_refund_audit BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION fail_refund_audit()`)
	_, err = s.Confirm(owner, refundCommand(c, 9731))
	require.Error(t, err)
	var state string
	require.NoError(t, db.QueryRow(`SELECT state FROM refund_requests WHERE id=$1`, c.ID).Scan(&state))
	require.Equal(t, "requested", state)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM financial_events WHERE kind='refund'`).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='refund_observed'`).Scan(&count))
	require.Equal(t, 1, count)
	exec(t, db, `DROP TRIGGER fail_refund_audit ON admin_audit`)
	_, err = s.Confirm(owner, refundCommand(c, 9731))
	require.NoError(t, err)
}
func TestRefundSQLOverRefundObservationRetainedWithoutInventingPolicy(t *testing.T) {
	db, s, c, auth, owner, _, _ := refundFixture(t)
	_, err := s.Request(owner, c)
	require.NoError(t, err)
	auth.amount = 205
	result, err := s.Confirm(owner, refundCommand(c, 9740))
	require.ErrorIs(t, err, ErrRefundResolution)
	require.NotEmpty(t, result.ObservationID)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM financial_events WHERE kind='refund'`).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='refund_observed'`).Scan(&count))
	require.Equal(t, 1, count)
}
