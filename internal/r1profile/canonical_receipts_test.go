package r1profile

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/payment"
)

func TestCanonicalReceiptsMainSQLCrashReplayHoldAndUnknownCreateRecovery(t *testing.T) {
	// Actual main uses the owner-selected snapshot model, with local PSP only.
	f := newCanonicalAuthFixture(t)
	_, err := f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=clock_timestamp()-interval '2 minutes';UPDATE sales_policy SET mode='open',revision=revision+1`)
	require.NoError(t, err)
	offer := seedCanonicalMonthly(t, f, time.Now().UTC().Truncate(time.Microsecond))
	sim, err := payment.NewLocalPlategaSimulator(strings.Repeat("s", 40))
	require.NoError(t, err)
	var unavailable bool
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		down := unavailable
		mu.Unlock()
		if down && r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/transaction/") {
			w.WriteHeader(503)
			return
		}
		sim.Handler().ServeHTTP(w, r)
	}))
	defer server.Close()
	business := businessFixturePolicy()
	business.Checkout = localCheckoutFixture(server.URL)
	business.Checkout.Workers = financeFixturePolicy()
	businessJSON, _ := json.Marshal(business)
	process := startManagedCanonicalProcess(t, f, []string{"R1_BUSINESS_POLICY=" + string(businessJSON), "R1_PLATEGA_SIMULATOR_SECRET=" + business.Checkout.Secret})
	assertion := signedCanonicalAssertion(f.auth.Config.BotToken, 90123, time.Now().Add(-time.Second))
	login, _ := json.Marshal(map[string]string{"initData": assertion})
	status, raw, cookies := process.Request("POST", "/api/auth/telegram/miniapp", string(login), nil)
	require.Equal(t, 200, status, string(raw))
	require.Len(t, cookies, 1)
	cookie := cookies[0]
	var owner string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=90123`).Scan(&owner))
	acceptPurchaseLegal(t, f, offer, time.Now(), process.Request, cookie)
	selection, _ := json.Marshal(orderdto.Request{SchemaVersion: 1, OwnerRef: owner, Kind: "ordinary_period", ProductRef: offer, Quantity: 3, Currency: "RUB", Revision: 1})
	status, raw, _ = process.Request("POST", "/api/user/orders/quote", string(selection), cookie)
	require.Equal(t, 201, status, string(raw))
	var quote orderdto.ReadView
	require.NoError(t, json.Unmarshal(raw, &quote))
	control := func(method, path, body string) (int, []byte) {
		req, err := http.NewRequest(method, server.URL+path, strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("X-MerchantId", payment.LocalSimulatorMerchant)
		req.Header.Set("X-Secret", business.Checkout.Secret)
		req.Header.Set("Content-Type", "application/json")
		res, err := server.Client().Do(req)
		require.NoError(t, err)
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		return res.StatusCode, b
	}
	status, _ = control("POST", "/__sim/fault", `{"mode":"lose_next_create_response"}`)
	require.Equal(t, 200, status)
	status, raw, _ = process.Request("POST", "/api/user/orders/"+quote.ID+"/pay", quote.Purchased.SnapshotHash, cookie)
	require.Equal(t, 200, status, string(raw))
	var unknown orderdto.ReadView
	require.NoError(t, json.Unmarshal(raw, &unknown))
	require.Equal(t, "unknown", unknown.Status)
	require.Empty(t, unknown.PaymentURL)
	var external *string
	require.NoError(t, f.f.DB.QueryRow(`SELECT external_tx FROM payment_attempts WHERE order_id=$1`, quote.ID).Scan(&external))
	require.Nil(t, external, "lost response must remain unknown, no invented tx")
	_, raw = control("GET", "/__sim/transactions", "")
	var list struct {
		Transactions []struct{ ID, Payload string }
	}
	require.NoError(t, json.Unmarshal(raw, &list))
	require.Len(t, list.Transactions, 1)
	tx := list.Transactions[0]

	body, _ := json.Marshal(map[string]any{"id": tx.ID, "status": "CONFIRMED", "amount": json.Number("199.00"), "currency": "RUB", "payload": tx.Payload, "paymentMethod": 2})
	deliver := func(secret string) int {
		req, err := http.NewRequest("POST", "http://127.0.0.1:8084/payment/webhook/platega", strings.NewReader(string(body)))
		require.NoError(t, err)
		req.Header.Set("X-MerchantId", payment.LocalSimulatorMerchant)
		req.Header.Set("X-Secret", secret)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		res.Body.Close()
		return res.StatusCode
	}
	require.Equal(t, 401, deliver("wrong"))
	// Receipt ACK is independent of end-user session/restore availability.
	_, err = f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=true`)
	require.NoError(t, err)
	mu.Lock()
	unavailable = true
	mu.Unlock()
	var wg sync.WaitGroup
	codes := make(chan int, 4)
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); codes <- deliver(business.Checkout.Secret) }()
	}
	wg.Wait()
	close(codes)
	for code := range codes {
		require.Equal(t, 200, code)
	}
	var receipts, events, rights int
	require.NoError(t, f.f.DB.QueryRow(`SELECT (SELECT count(*) FROM payment_inbox WHERE origin='webhook'),(SELECT count(*) FROM financial_events WHERE order_id=$1),(SELECT count(*) FROM access_periods WHERE source_order=$1)`, quote.ID).Scan(&receipts, &events, &rights))
	require.Equal(t, 1, receipts)
	require.Zero(t, events)
	require.Zero(t, rights)
	// Failure before the inbox commit must never ACK even an identical retry.
	_, err = f.f.DB.Exec(`CREATE FUNCTION receipt_fail() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic receipt failure'; END $$;CREATE TRIGGER receipt_fail BEFORE INSERT ON payment_inbox FOR EACH ROW EXECUTE FUNCTION receipt_fail()`)
	require.NoError(t, err)
	require.Equal(t, 503, deliver(business.Checkout.Secret))
	_, err = f.f.DB.Exec(`DROP TRIGGER receipt_fail ON payment_inbox;DROP FUNCTION receipt_fail()`)
	require.NoError(t, err)
	process.Kill()
	process.Start()
	require.Equal(t, 200, deliver(business.Checkout.Secret))
	mu.Lock()
	unavailable = false
	mu.Unlock()
	// An early CONFIRMED hint cannot grant money while private GET is PENDING.
	// The original receipt must remain retryable through provider convergence.
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		var polled int
		require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM payment_inbox WHERE origin='poll' AND status='PENDING'`).Scan(&polled))
		if polled > 0 {
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("pending provider snapshot was not checked")
		case <-tick.C:
		}
	}
	var receiptState string
	require.NoError(t, f.f.DB.QueryRow(`SELECT state FROM payment_inbox WHERE origin='webhook'`).Scan(&receiptState))
	require.Equal(t, "received", receiptState)
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM financial_events WHERE order_id=$1`, quote.ID).Scan(&events))
	require.Zero(t, events)
	status, _ = control("POST", "/__sim/transactions/"+tx.ID+"/CONFIRMED", "")
	require.Equal(t, 200, status)
	// Money may be recorded while held; entitlement application must stay closed.
	deadline.Reset(20 * time.Second)
	for {
		require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM financial_events WHERE order_id=$1`, quote.ID).Scan(&events))
		if events == 1 {
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("receipt recovery did not record verified money")
		case <-tick.C:
		}
	}
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM access_periods WHERE source_order=$1`, quote.ID).Scan(&rights))
	require.Zero(t, rights)
	_, err = f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false`)
	require.NoError(t, err)
	deadline.Reset(20 * time.Second)
	for {
		require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM access_periods WHERE source_order=$1`, quote.ID).Scan(&rights))
		if rights == 1 {
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("paid obligation did not resume after hold")
		case <-tick.C:
		}
	}
	process.Kill()
	process.Start()
	require.Equal(t, 200, deliver(business.Checkout.Secret))
	require.NoError(t, f.f.DB.QueryRow(`SELECT (SELECT count(*) FROM financial_events WHERE order_id=$1),(SELECT count(*) FROM access_periods WHERE source_order=$1),(SELECT count(*) FROM payment_attempts WHERE order_id=$1)`, quote.ID).Scan(&events, &rights, &receipts))
	require.Equal(t, 1, events)
	require.Equal(t, 1, rights)
	require.Equal(t, 1, receipts)
	_, raw = control("GET", "/__sim/transactions", "")
	require.NoError(t, json.Unmarshal(raw, &list))
	require.Len(t, list.Transactions, 1, "never recreate an unknown charge")
}
