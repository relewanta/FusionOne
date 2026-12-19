package v1candidate

import (
	"bytes"
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/contracts/integration"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/payment"
)

func TestG03CompoundAddonExpiryFuturePaidAndLateSimulatorPayment(t *testing.T) {
	ctx := context.Background()
	db, catalogReader, _, base, _ := draftFixture(t)
	clock := time.Now().UTC().Truncate(time.Microsecond)
	policy := DraftPolicy{TTL: 2 * time.Second, DataPolicyRef: "fixture-only-no-production-approval", Limits: orderdraft.Limits{DeviceMaximumKnown: true, PSPMaximumKnown: true, DeviceMaximum: 10, PSPMaximumMinor: 100000, DeviceEvidenceRef: "synthetic-device-capability", PSPEvidenceRef: "synthetic-merchant-capability"}}
	drafts, err := NewDraftStore(ctx, db, policy, func() time.Time { return clock })
	require.NoError(t, err)
	terms, err := catalogReader.Select(ctx, base.OfferID)
	require.NoError(t, err)
	seedSafeInboundFixture(t, db, terms.Snapshot().PolicyHash, clock)
	_, err = db.Exec(`UPDATE inbound_guard_state SET observed_at=$1`, clock)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE inbound_policy_checks SET checked_at=$1::timestamptz,valid_until=$1::timestamptz+interval '100 years'`, clock)
	require.NoError(t, err)
	allocator, err := NewPeriodAllocator(ctx, db, func() time.Time { return clock }, periodFixtureAuthority{}, periodFixtureAuthority{})
	require.NoError(t, err)
	base.ID = id(2290)
	paidPeriodSource(t, db, drafts, base, clock, 2291)
	old, err := allocator.AllocatePaid(ctx, base.ID, base.OwnerID)
	require.NoError(t, err)
	_, err = allocator.ConfirmActivation(ctx, boundary(old, clock))
	require.NoError(t, err)

	secret := strings.Repeat("s", 40)
	sim, err := payment.NewLocalPlategaSimulator(secret)
	require.NoError(t, err)
	server := httptest.NewServer(sim.Handler())
	t.Cleanup(server.Close)
	cfg := payment.ExactConfig{OrderReturnOrigin: "https://account.example.test", AllowedReturnOrigins: []string{"https://account.example.test"}, Endpoint: server.URL, MerchantID: payment.LocalSimulatorMerchant, Secret: secret, Fixture: true, Capabilities: integration.MerchantCapabilities{Provider: "platega", Merchant: payment.LocalSimulatorMerchant, Currency: "RUB", MinimumMinor: integration.IntCapability{Known: true, Value: 1}, MaximumMinor: integration.IntCapability{Known: true, Value: 100000}, ReferenceMaxBytes: integration.IntCapability{Known: true, Value: 2048}, RegistryRecovery: true, Scope: "synthetic"}, CurrentPayloadKey: "fixture_v1", PayloadKeys: map[string][]byte{"fixture_v1": bytes.Repeat([]byte{7}, 32)}, Timeout: time.Second}
	provider, err := payment.NewExactPlatega(cfg)
	require.NoError(t, err)
	journal, err := NewAttemptJournal(drafts)
	require.NoError(t, err)
	checkout, err := NewSnapshotCheckout(journal, provider)
	require.NoError(t, err)
	money, err := NewMoneyStore(journal)
	require.NoError(t, err)
	recordInvoice := func(d Draft, attemptID, transaction string) MoneyResult {
		t.Helper()
		record, readErr := journal.Read(ctx, attemptID, d.OwnerID)
		require.NoError(t, readErr)
		request, requestErr := http.NewRequest(http.MethodPost, server.URL+"/__sim/transactions/"+transaction+"/CONFIRMED", nil)
		require.NoError(t, requestErr)
		request.Header.Set("X-MerchantId", payment.LocalSimulatorMerchant)
		request.Header.Set("X-Secret", secret)
		response, sendErr := server.Client().Do(request)
		require.NoError(t, sendErr)
		response.Body.Close()
		require.Equal(t, http.StatusOK, response.StatusCode)
		status, lookupErr := provider.Lookup(ctx, exactAttemptContext(record), transaction)
		require.NoError(t, lookupErr)
		paidAt, ref, timeErr := provider.SimulatedPaidTime(ctx, status)
		require.NoError(t, timeErr)
		result, recordErr := money.RecordVerified(ctx, status, ServerPaidTime{Provider: "platega", Merchant: payment.LocalSimulatorMerchant, Transaction: transaction, Reference: ref, PaidAt: paidAt, Known: true})
		require.NoError(t, recordErr)
		return result
	}
	confirmAndRecord := func(d Draft, attemptID string) MoneyResult {
		t.Helper()
		invoice, openErr := checkout.Open(ctx, AttemptCommand{ID: attemptID, OrderID: d.ID, OwnerID: d.OwnerID, Provider: "platega", Merchant: payment.LocalSimulatorMerchant, SnapshotHash: d.Quote.Hash()})
		require.NoError(t, openErr)
		return recordInvoice(d, attemptID, invoice.ExternalTx)
	}

	seedOpenSalesFixture(t, db)
	futureCommand := base
	futureCommand.ID = id(2295)
	futureDraft, err := drafts.CreateOrdinary(ctx, futureCommand)
	require.NoError(t, err)
	futurePaid := confirmAndRecord(futureDraft, id(2296))
	require.Equal(t, "pending", futurePaid.JobState)
	future, err := allocator.AllocatePaid(ctx, futureDraft.ID, base.OwnerID)
	require.NoError(t, err)
	require.True(t, future.Period.Start.After(clock), "future paid source remains scheduled before its boundary")

	view, err := allocator.ReadTerms(ctx, base.OwnerID)
	require.NoError(t, err)
	addonCommand := AddonDraftCommand{ID: id(2297), OwnerID: base.OwnerID, PeriodID: old.ID, Channel: "web", Quantity: 1, ExpectedPeriodRevision: view.Current.PeriodRevision, ExpectedAnchorVersion: view.Current.AnchorVersion, ExpectedBaseLimit: view.Devices}
	addon, err := drafts.CreateAddon(ctx, addonCommand)
	require.NoError(t, err)
	addonInvoice, err := checkout.Open(ctx, AttemptCommand{ID: id(2298), OrderID: addon.ID, OwnerID: base.OwnerID, Provider: "platega", Merchant: payment.LocalSimulatorMerchant, SnapshotHash: addon.Quote.Hash()})
	require.NoError(t, err)
	if wait := time.Until(addon.ValidUntil.Add(10 * time.Millisecond)); wait > 0 {
		time.Sleep(wait)
	}
	latePaid := recordInvoice(addon, id(2298), addonInvoice.ExternalTx)
	require.Equal(t, "pending", latePaid.JobState)

	clock = future.Period.Start.Add(time.Second)
	_, err = allocator.ApplyAddon(ctx, addon.ID, base.OwnerID)
	require.ErrorIs(t, err, ErrAllocationResolution)
	current, err := allocator.ReadTerms(ctx, base.OwnerID)
	require.NoError(t, err)
	require.Equal(t, future.ID, current.Current.ID, "the paid future period becomes current")
	require.EqualValues(t, base.Devices, current.Devices, "expired add-on never changes the new paid period")
	var events, grants, periods, cases int
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM financial_events WHERE order_id=$1 AND kind='paid'),(SELECT count(*) FROM device_extensions WHERE source_order=$1),(SELECT count(*) FROM access_periods WHERE user_id=$2),(SELECT count(*) FROM admin_audit WHERE action='addon_resolution' AND safe_diff->>'order_id'=$1::text)`, addon.ID, base.OwnerID).Scan(&events, &grants, &periods, &cases))
	require.Equal(t, 1, events, "provider-confirmed late money is preserved once")
	require.Zero(t, grants)
	require.Equal(t, 2, periods)
	require.Equal(t, 1, cases)
	require.NotEmpty(t, addonInvoice.ExternalTx)
}

func recordAddonPaidFixture(t *testing.T, db *sql.DB, draft Draft, paidAt time.Time, n int) {
	t.Helper()
	exec(t, db, `INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,external_tx,state,provider_status) VALUES($1,$2,$3,'fixture','fixture',$4,'terminal','CONFIRMED')`, id(n), draft.ID, draft.OwnerID, id(n))
	exec(t, db, `INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at,applied_at) VALUES($1,$2,$3,$4,'paid',$5,'RUB',$6,'{"fixture":true}','fixture-verified',$7,$8,$8)`, id(n+1), draft.ID, draft.OwnerID, id(n), draft.Quote.Snapshot().AmountMinor, "fixture-addon-paid/"+draft.ID, paidAt, paidAt.Add(time.Microsecond))
	exec(t, db, `UPDATE orders SET status='paid' WHERE id=$1`, draft.ID)
	exec(t, db, `INSERT INTO fulfillment_jobs(order_id,user_id,paid_event_id,state,created_at,updated_at) VALUES($1,$2,$3,'pending',$4,$4)`, draft.ID, draft.OwnerID, id(n+1), paidAt.Add(time.Microsecond))
}

func TestAddonApplySQLUnknownProviderTimeNeedsResolution(t *testing.T) {
	db, drafts, allocator, owner, command, now := addonDraftFixture(t)
	draft, err := drafts.CreateAddon(context.Background(), command)
	require.NoError(t, err)
	exec(t, db, `INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,external_tx,state,provider_status) VALUES($1,$2,$3,'fixture','fixture',$4,'terminal','CONFIRMED')`, id(1891), draft.ID, draft.OwnerID, id(1891))
	exec(t, db, `INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at,applied_at,payment_confirmed_at) VALUES($1,$2,$3,$4,'paid',$5,'RUB',$6,'{"fixture":true}','fixture',NULL,$7,$7,$7)`, id(1892), draft.ID, draft.OwnerID, id(1891), draft.Quote.Snapshot().AmountMinor, "fixture-unknown-time/"+draft.ID, *now)
	exec(t, db, `UPDATE orders SET status='paid' WHERE id=$1`, draft.ID)
	exec(t, db, `INSERT INTO fulfillment_jobs(order_id,user_id,paid_event_id,state,created_at,updated_at) VALUES($1,$2,$3,'pending',$4,$4)`, draft.ID, draft.OwnerID, id(1892), *now)
	_, err = allocator.ApplyAddon(context.Background(), draft.ID, owner.OwnerID)
	require.ErrorIs(t, err, ErrAllocationResolution)
	var state string
	require.NoError(t, db.QueryRow(`SELECT state FROM fulfillment_jobs WHERE order_id=$1`, draft.ID).Scan(&state))
	require.Equal(t, "resolution_required", state)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM device_extensions WHERE source_order=$1`, draft.ID).Scan(&count))
	require.Zero(t, count)
}

func TestAddonConfirmedWithoutProviderTimeUsesProvenBounds(t *testing.T) {
	for _, mode := range []string{"before_expiry", "at_expiry"} {
		t.Run(mode, func(t *testing.T) {
			db, drafts, allocator, owner, command, now := addonDraftFixture(t)
			draft, err := drafts.CreateAddon(context.Background(), command)
			require.NoError(t, err)
			seedOpenSalesFixture(t, db)
			_, fixture, _, _, sim, _, _ := checkoutFixture(t, true)
			journal, err := NewAttemptJournal(drafts)
			require.NoError(t, err)
			checkout, err := NewSnapshotCheckout(journal, fixture.provider)
			require.NoError(t, err)
			c := AttemptCommand{ID: id(1893), OrderID: draft.ID, OwnerID: draft.OwnerID, Provider: "platega", Merchant: checkoutMerchant, SnapshotHash: draft.Quote.Hash()}
			_, err = checkout.Open(context.Background(), c)
			require.NoError(t, err)
			sim.mode.Store("confirmed")
			a, err := journal.Read(context.Background(), c.ID, c.OwnerID)
			require.NoError(t, err)
			status, err := fixture.provider.(*payment.ExactPlatega).Lookup(context.Background(), exactAttemptContext(a), checkoutTx)
			require.NoError(t, err)
			if mode == "at_expiry" {
				*now = draft.Quote.Snapshot().Addon.ValidUntil
			}
			money, err := NewMoneyStore(journal)
			require.NoError(t, err)
			result, err := money.RecordVerified(context.Background(), status, ServerPaidTime{})
			require.NoError(t, err)
			if mode == "before_expiry" {
				require.Equal(t, "pending", result.JobState)
				applied, e := allocator.ApplyAddon(context.Background(), draft.ID, owner.OwnerID)
				require.NoError(t, e)
				require.True(t, applied.End.Equal(draft.Quote.Snapshot().Addon.PeriodEnd))
			} else {
				require.Equal(t, "resolution_required", result.JobState)
				_, e := allocator.ApplyAddon(context.Background(), draft.ID, owner.OwnerID)
				require.ErrorIs(t, e, ErrAllocationResolution)
			}
			var paid sql.NullTime
			require.NoError(t, db.QueryRow(`SELECT provider_paid_at FROM financial_events WHERE id=$1`, result.EventID).Scan(&paid))
			require.False(t, paid.Valid)
		})
	}
}
func TestAddonApplySQLConcurrentReplayOneSourceAndTerminalWholeCap(t *testing.T) {
	db, d, a, c, command, now := addonDraftFixture(t)
	ctx := context.Background()
	draft, err := d.CreateAddon(ctx, command)
	require.NoError(t, err)
	recordAddonPaidFixture(t, db, draft, now.Add(time.Microsecond), 1901)
	*now = now.Add(time.Millisecond)
	_, err = a.AllocatePaid(ctx, draft.ID, c.OwnerID)
	require.ErrorIs(t, err, orderdraft.ErrInvalid, "addon source cannot create an ordinary period")
	var wg sync.WaitGroup
	out := make(chan error, 6)
	ids := make(chan string, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); r, err := a.ApplyAddon(ctx, draft.ID, c.OwnerID); out <- err; ids <- r.ID }()
	}
	wg.Wait()
	close(out)
	close(ids)
	for err := range out {
		require.NoError(t, err)
	}
	var expected string
	for id := range ids {
		if expected == "" {
			expected = id
		}
		require.Equal(t, expected, id)
	}
	v, err := a.ReadTerms(ctx, c.OwnerID)
	require.NoError(t, err)
	require.EqualValues(t, 5, v.Devices)
	require.Equal(t, draft.Quote.Snapshot().Addon.PeriodEnd, v.Current.Period.End)
	require.Equal(t, "pending_activation", v.Current.State)
	var baseStatus, addonStatus string
	require.NoError(t, db.QueryRow(`SELECT (SELECT status FROM orders WHERE id=$1),(SELECT status FROM orders WHERE id=$2)`, c.ID, draft.ID).Scan(&baseStatus, &addonStatus))
	require.Equal(t, "fulfilled", baseStatus)
	require.Equal(t, "access_pending", addonStatus)
	proof := boundary(*v.Current, *now)
	_, err = a.ConfirmActivation(ctx, proof)
	require.ErrorIs(t, err, ErrActivationProof, "old base cap cannot acknowledge addon")
	proof.Devices = v.Devices
	_, err = a.ConfirmActivation(ctx, proof)
	require.NoError(t, err)
	require.NoError(t, db.QueryRow(`SELECT status FROM orders WHERE id=$1`, draft.ID).Scan(&addonStatus))
	require.Equal(t, "fulfilled", addonStatus)
	var grants, periods int
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM device_extensions),(SELECT count(*) FROM access_periods)`).Scan(&grants, &periods))
	require.Equal(t, 1, grants)
	require.Equal(t, 1, periods)
	_, err = a.ApplyAddon(ctx, draft.ID, userB)
	require.Error(t, err)
	*now = draft.Quote.Snapshot().Addon.PeriodEnd
	v, err = a.ReadTerms(ctx, c.OwnerID)
	require.NoError(t, err)
	require.Zero(t, v.Devices)
	r, err := a.ApplyAddon(ctx, draft.ID, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, expected, r.ID, "expiry never reallocates an old source")
}
func TestAddonApplySQLCompetingInvoicesHaveOneGrantAndDurableCase(t *testing.T) {
	db, d, a, c, command, now := addonDraftFixture(t)
	ctx := context.Background()
	first, err := d.CreateAddon(ctx, command)
	require.NoError(t, err)
	other := command
	other.ID = id(1930)
	second, err := d.CreateAddon(ctx, other)
	require.NoError(t, err)
	recordAddonPaidFixture(t, db, first, now.Add(time.Microsecond), 1941)
	recordAddonPaidFixture(t, db, second, now.Add(time.Microsecond), 1951)
	*now = now.Add(time.Millisecond)
	start := make(chan struct{})
	out := make(chan error, 2)
	var wg sync.WaitGroup
	for _, order := range []string{first.ID, second.ID} {
		wg.Add(1)
		go func(order string) {
			defer wg.Done()
			<-start
			_, err := a.ApplyAddon(ctx, order, c.OwnerID)
			out <- err
		}(order)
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
	var grants, events, cases int
	var unresolved string
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM device_extensions),(SELECT count(*) FROM financial_events),(SELECT count(*) FROM admin_audit WHERE action='addon_resolution'),(SELECT order_id FROM fulfillment_jobs WHERE state='resolution_required')`).Scan(&grants, &events, &cases, &unresolved))
	require.Equal(t, 1, grants)
	require.Equal(t, 3, events)
	require.Equal(t, 1, cases)
	_, err = a.ApplyAddon(ctx, unresolved, c.OwnerID)
	require.ErrorIs(t, err, ErrAllocationResolution)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='addon_resolution'`).Scan(&cases))
	require.Equal(t, 1, cases)
	var refundAction bool
	require.NoError(t, db.QueryRow(`SELECT 'refund_request'=ANY(allowed_actions) FROM orders WHERE id=$1`, unresolved).Scan(&refundAction))
	require.True(t, refundAction)
}
func TestAddonApplySQLExpiredAfterRenewalNeverCreatesNewPeriod(t *testing.T) {
	db, d, a, c, command, now := addonDraftFixture(t)
	ctx := context.Background()
	quote, err := d.CreateAddon(ctx, command)
	require.NoError(t, err)
	recordAddonPaidFixture(t, db, quote, now.Add(time.Microsecond), 2001)
	renewal := c
	renewal.ID = id(2030)
	renewal.Devices = 3
	paidPeriodSource(t, db, d, renewal, *now, 2031)
	next, err := a.AllocatePaid(ctx, renewal.ID, c.OwnerID)
	require.NoError(t, err)
	*now = next.Period.Start
	_, err = a.ApplyAddon(ctx, quote.ID, c.OwnerID)
	require.ErrorIs(t, err, ErrAllocationResolution)
	v, err := a.ReadTerms(ctx, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, next.ID, v.Current.ID)
	require.EqualValues(t, 3, v.Devices)
	var periods, grants, cases int
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM access_periods),(SELECT count(*) FROM device_extensions),(SELECT count(*) FROM admin_audit WHERE reason='quote_expired')`).Scan(&periods, &grants, &cases))
	require.Equal(t, 2, periods)
	require.Zero(t, grants)
	require.Equal(t, 1, cases)
}
func TestAddonApplySQLGrantAndResolutionAreAtomic(t *testing.T) {
	t.Run("grant", func(t *testing.T) {
		db, d, a, c, command, now := addonDraftFixture(t)
		ctx := context.Background()
		q, err := d.CreateAddon(ctx, command)
		require.NoError(t, err)
		recordAddonPaidFixture(t, db, q, now.Add(time.Microsecond), 2101)
		*now = now.Add(time.Millisecond)
		exec(t, db, `CREATE FUNCTION fixture_addon_fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture_fault'; END $$; CREATE TRIGGER fixture_addon_fault BEFORE INSERT ON device_extensions FOR EACH ROW EXECUTE FUNCTION fixture_addon_fault()`)
		_, err = a.ApplyAddon(ctx, q.ID, c.OwnerID)
		require.Error(t, err)
		var grants int
		var state string
		require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM device_extensions),(SELECT state FROM fulfillment_jobs WHERE order_id=$1)`, q.ID).Scan(&grants, &state))
		require.Zero(t, grants)
		require.Equal(t, "pending", state)
		exec(t, db, `DROP TRIGGER fixture_addon_fault ON device_extensions`)
		_, err = a.ApplyAddon(ctx, q.ID, c.OwnerID)
		require.NoError(t, err)
	})
	t.Run("case", func(t *testing.T) {
		db, d, a, c, command, now := addonDraftFixture(t)
		ctx := context.Background()
		q, err := d.CreateAddon(ctx, command)
		require.NoError(t, err)
		recordAddonPaidFixture(t, db, q, now.Add(time.Microsecond), 2201)
		exec(t, db, `UPDATE access_periods SET revision=revision+1 WHERE id=$1`, command.PeriodID)
		*now = now.Add(time.Millisecond)
		exec(t, db, `CREATE FUNCTION fixture_case_fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture_fault'; END $$; CREATE TRIGGER fixture_case_fault BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION fixture_case_fault()`)
		_, err = a.ApplyAddon(ctx, q.ID, c.OwnerID)
		require.Error(t, err)
		var state string
		require.NoError(t, db.QueryRow(`SELECT state FROM fulfillment_jobs WHERE order_id=$1`, q.ID).Scan(&state))
		require.Equal(t, "pending", state)
		exec(t, db, `DROP TRIGGER fixture_case_fault ON admin_audit`)
		_, err = a.ApplyAddon(ctx, q.ID, c.OwnerID)
		require.ErrorIs(t, err, ErrAllocationResolution)
		var cases, grants int
		require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM admin_audit WHERE reason='saved_period_changed'),(SELECT count(*) FROM device_extensions)`).Scan(&cases, &grants))
		require.Equal(t, 1, cases)
		require.Zero(t, grants)
	})
}
