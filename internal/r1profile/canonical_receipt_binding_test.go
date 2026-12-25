package r1profile

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/payment"
)

func receiptRequest(h http.Handler, body []byte, secret string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/payment/webhook/platega", strings.NewReader(string(body)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-MerchantId", payment.LocalSimulatorMerchant)
	r.Header.Set("X-Secret", secret)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func simulatedReceipt(t *testing.T, server *httptest.Server, secret string) ([]byte, string) {
	t.Helper()
	r, err := http.NewRequest("GET", server.URL+"/__sim/transactions", nil)
	require.NoError(t, err)
	r.Header.Set("X-MerchantId", payment.LocalSimulatorMerchant)
	r.Header.Set("X-Secret", secret)
	res, err := server.Client().Do(r)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, 200, res.StatusCode)
	var list struct {
		Transactions []struct{ ID, Payload string }
	}
	require.NoError(t, json.NewDecoder(res.Body).Decode(&list))
	require.Len(t, list.Transactions, 1)
	raw, err := json.Marshal(map[string]any{"id": list.Transactions[0].ID, "status": "CONFIRMED", "amount": json.Number("249.00"), "currency": "RUB", "payload": list.Transactions[0].Payload, "paymentMethod": 2})
	require.NoError(t, err)
	return raw, list.Transactions[0].ID
}

func TestCanonicalReceiptBindingSQLNoGuardStartupRetainsCallbacksDuringHold(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	require.Nil(t, f.cfg.Auth.Guard)
	sim, err := payment.NewLocalPlategaSimulator(strings.Repeat("s", 40))
	require.NoError(t, err)
	server := httptest.NewServer(sim.Handler())
	defer server.Close()
	c := localCheckoutFixture(server.URL)
	f.cfg.Business = businessFixturePolicy()
	f.cfg.Business.Checkout = c
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	defer started.close()
	provider, err := c.provider()
	require.NoError(t, err)
	// An already-existing external invoice is a synthetic fixture, never a public create.
	_, err = provider.Create(t.Context(), payment.ExactContext{OrderID: uuid.NewString(), OwnerID: uuid.NewString(), AttemptID: uuid.NewString(), SnapshotHash: strings.Repeat("a", 64), AmountMinor: 24900, Currency: "RUB", AccountRevision: 1, ValidUntil: f.now.Add(time.Minute)}, func(string, string, time.Time) error { return nil })
	require.NoError(t, err)
	body, _ := simulatedReceipt(t, server, c.Secret)
	_, err = f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=true`)
	require.NoError(t, err)
	require.Equal(t, 401, receiptRequest(started.handler(), body, "wrong").Code)
	var wg sync.WaitGroup
	results := make(chan int, 4)
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); results <- receiptRequest(started.handler(), body, c.Secret).Code }()
	}
	wg.Wait()
	close(results)
	for code := range results {
		require.Equal(t, 200, code)
	}
	var receipts, events int
	require.NoError(t, f.f.DB.QueryRow(`SELECT (SELECT count(*) FROM payment_inbox WHERE origin='webhook'),(SELECT count(*) FROM financial_events WHERE kind='paid' AND user_id NOT IN($1,$2))`, f.f.Owner, f.f.OtherOwner).Scan(&receipts, &events))
	require.Equal(t, 1, receipts)
	require.Zero(t, events)
	_, err = f.f.DB.Exec(`CREATE FUNCTION reject_bound_receipt() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic inbox outage'; END $$;CREATE TRIGGER reject_bound_receipt BEFORE INSERT ON payment_inbox FOR EACH ROW EXECUTE FUNCTION reject_bound_receipt()`)
	require.NoError(t, err)
	require.Equal(t, 503, receiptRequest(started.handler(), body, c.Secret).Code)
	_, err = f.f.DB.Exec(`DROP TRIGGER reject_bound_receipt ON payment_inbox;DROP FUNCTION reject_bound_receipt()`)
	require.NoError(t, err)
	restarted, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	defer restarted.close()
	require.Equal(t, 200, receiptRequest(restarted.handler(), body, c.Secret).Code)
}

func TestCanonicalReceiptBindingSQLNoGuardReconcilesMoneyButActivationRemainsFenced(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	// Owned disposable state only. Use real simulator/server time consistently.
	f.now = time.Now().UTC().Truncate(time.Microsecond)
	clock := func() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }
	f.auth.Now = clock
	_, err := f.f.DB.Exec(`UPDATE security_recovery_state SET restore_completed_at=$1`, f.now.Add(-time.Minute))
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`UPDATE sales_policy SET mode='open',revision=revision+1`)
	require.NoError(t, err)
	offer := seedCanonicalMonthly(t, f, f.now)
	sim, err := payment.NewLocalPlategaSimulator(strings.Repeat("s", 40))
	require.NoError(t, err)
	server := httptest.NewServer(sim.Handler())
	defer server.Close()
	c := businessFixturePolicy()
	c.Checkout = localCheckoutFixture(server.URL)
	c.Checkout.Workers = financeFixturePolicy()
	allocator, err := v1candidate.NewPeriodAllocator(t.Context(), f.startup.db, clock, nil, nil)
	require.NoError(t, err)
	ingress, err := NewCanonicalIngress(t.Context(), f.startup.db, allocator, f.auth)
	require.NoError(t, err)
	require.Nil(t, ingress.c.Guard)
	require.NoError(t, ingress.bindBusiness(t.Context(), c))
	require.NotNil(t, ingress.finance)
	f.startup.ingress = ingress.Handler()
	cookie, _ := f.mini(t, 9918201)
	var owner string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=9918201`).Scan(&owner))
	acceptPurchaseLegal(t, f, offer, f.now, recorderCanonicalRequest(f), cookie)
	selection, _ := json.Marshal(orderdto.Request{SchemaVersion: 1, OwnerRef: owner, Kind: "ordinary_period", ProductRef: offer, Quantity: 4, Currency: "RUB", Revision: 1})
	w := f.request("POST", "/api/user/orders/quote", string(selection), cookie)
	require.Equal(t, 201, w.Code, w.Body.String())
	var quote orderdto.ReadView
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &quote))
	pay := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/user/orders/"+quote.ID+"/pay", nil)
		r.Host = "my.example.test"
		r.AddCookie(cookie)
		r.Header.Set("If-Match", quote.Purchased.SnapshotHash)
		w := httptest.NewRecorder()
		f.startup.handler().ServeHTTP(w, r)
		return w
	}
	require.Equal(t, http.StatusConflict, pay().Code)
	drafts, err := v1candidate.NewConsentedDraftStore(t.Context(), f.startup.db, v1candidate.DraftPolicy{TTL: time.Minute, Limits: c.Limits, DataPolicyRef: c.DataPolicyRef}, clock)
	require.NoError(t, err)
	journal, err := v1candidate.NewAttemptJournal(drafts)
	require.NoError(t, err)
	cmd := v1candidate.AttemptCommand{ID: uuid.NewString(), OrderID: quote.ID, OwnerID: owner, Provider: "platega", Merchant: payment.LocalSimulatorMerchant, SnapshotHash: quote.Purchased.SnapshotHash}
	attempt, err := journal.Claim(t.Context(), cmd)
	require.NoError(t, err)
	prepared := attempt.Prepared.UnverifiedServerContext()
	provider, err := c.Checkout.provider()
	require.NoError(t, err)
	_, err = provider.Create(t.Context(), payment.ExactContext{OrderID: cmd.OrderID, OwnerID: owner, AttemptID: cmd.ID, SnapshotHash: cmd.SnapshotHash, AmountMinor: prepared.AmountMinor, Currency: prepared.Currency, AccountRevision: prepared.AccountRevision, ValidUntil: prepared.ValidUntil}, func(string, string, time.Time) error { return nil })
	require.NoError(t, err)
	// Simulate a lost create response: SQL has no transaction ID. Only the signed
	// callback plus private verified lookup may recover it, with no second create.
	body, transaction := simulatedReceipt(t, server, c.Checkout.Secret)
	_, err = f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=true`)
	require.NoError(t, err)
	require.Equal(t, 200, receiptRequest(ingress.Handler(), body, c.Checkout.Secret).Code)
	bounded, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	require.Error(t, ingress.finance(bounded), "hold must close entitlement application")
	var events, periods int
	require.NoError(t, f.f.DB.QueryRow(`SELECT (SELECT count(*) FROM financial_events WHERE order_id=$1),(SELECT count(*) FROM access_periods WHERE source_order=$1)`, quote.ID).Scan(&events, &periods))
	require.Zero(t, events, "early CONFIRMED callback cannot override private PENDING state")
	require.Zero(t, periods)
	req, err := http.NewRequest("POST", server.URL+"/__sim/transactions/"+transaction+"/CONFIRMED", nil)
	require.NoError(t, err)
	req.Header.Set("X-MerchantId", payment.LocalSimulatorMerchant)
	req.Header.Set("X-Secret", c.Checkout.Secret)
	response, err := server.Client().Do(req)
	require.NoError(t, err)
	_, _ = io.Copy(io.Discard, response.Body)
	response.Body.Close()
	require.Equal(t, 200, response.StatusCode)
	_, err = f.f.DB.Exec(`UPDATE payment_attempts SET reconcile_after=clock_timestamp()-interval '1 second' WHERE id=$1`, cmd.ID)
	require.NoError(t, err)
	require.Error(t, ingress.finance(bounded))
	require.NoError(t, f.f.DB.QueryRow(`SELECT (SELECT count(*) FROM financial_events WHERE order_id=$1),(SELECT count(*) FROM access_periods WHERE source_order=$1)`, quote.ID).Scan(&events, &periods))
	require.Equal(t, 1, events)
	require.Zero(t, periods)
	var recovered string
	require.NoError(t, f.f.DB.QueryRow(`SELECT external_tx FROM payment_attempts WHERE id=$1`, cmd.ID).Scan(&recovered))
	require.Equal(t, transaction, recovered)
	_, err = f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false`)
	require.NoError(t, err)
	for range 2 {
		require.NoError(t, ingress.finance(bounded))
	}
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM access_periods WHERE source_order=$1`, quote.ID).Scan(&periods))
	require.Equal(t, 1, periods)
	var status string
	require.NoError(t, f.f.DB.QueryRow(`SELECT status FROM orders WHERE id=$1`, quote.ID).Scan(&status))
	require.Equal(t, "access_pending", status)
	require.Equal(t, http.StatusConflict, pay().Code)
	_, gotTransaction := simulatedReceipt(t, server, c.Checkout.Secret)
	require.Equal(t, transaction, gotTransaction)
}
