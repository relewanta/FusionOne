package r1profile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/payment"
)

func financeFixturePolicy() *FinanceWorkerConfig {
	return &FinanceWorkerConfig{Poll: v1candidate.PaymentReconcilePolicy{Batch: 10, Concurrency: 1, RPS: 10, RunBudget: 3 * time.Second, RequestTimeout: time.Second, Interval: time.Second, MaxAge: 30 * 24 * time.Hour, Grace: time.Minute}, ApplicationBatch: 10}
}
func TestCanonicalFinanceMainSQLConfirmedMoneyAllocatedOnceAndNativePending(t *testing.T) {
	// Actual main uses the owner-selected snapshot model, with local PSP only.
	f := newCanonicalAuthFixture(t)
	_, err := f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=clock_timestamp()-interval '2 minutes';UPDATE sales_policy SET mode='open',revision=revision+1`)
	require.NoError(t, err)
	offer := seedCanonicalMonthly(t, f, time.Now().UTC().Truncate(time.Microsecond))
	sim, err := payment.NewLocalPlategaSimulator(strings.Repeat("s", 40))
	require.NoError(t, err)
	server := httptest.NewServer(sim.Handler())
	defer server.Close()
	business := businessFixturePolicy()
	business.Checkout = localCheckoutFixture(server.URL)
	business.Checkout.Workers = financeFixturePolicy()
	businessJSON, _ := json.Marshal(business)
	request := startCanonicalProcess(t, f, []string{"R1_BUSINESS_POLICY=" + string(businessJSON), "R1_PLATEGA_SIMULATOR_SECRET=" + business.Checkout.Secret})
	assertion := signedCanonicalAssertion(f.auth.Config.BotToken, 89001, time.Now().Add(-time.Second))
	login, _ := json.Marshal(map[string]string{"initData": assertion})
	status, raw, cookies := request("POST", "/api/auth/telegram/miniapp", string(login), nil)
	require.Equal(t, 200, status, string(raw))
	require.Len(t, cookies, 1)
	cookie := cookies[0]
	var owner string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=89001`).Scan(&owner))
	acceptPurchaseLegal(t, f, offer, time.Now(), request, cookie)
	selection, _ := json.Marshal(orderdto.Request{SchemaVersion: 1, OwnerRef: owner, Kind: "ordinary_period", ProductRef: offer, Quantity: 4, Currency: "RUB", Revision: 1})
	status, raw, _ = request("POST", "/api/user/orders/quote", string(selection), cookie)
	require.Equal(t, 201, status, string(raw))
	var quote orderdto.ReadView
	require.NoError(t, json.Unmarshal(raw, &quote))
	status, raw, _ = request("POST", "/api/user/orders/"+quote.ID+"/pay", quote.Purchased.SnapshotHash, cookie)
	require.Equal(t, 200, status, string(raw))
	var tx string
	require.NoError(t, f.f.DB.QueryRow(`SELECT external_tx FROM payment_attempts WHERE order_id=$1`, quote.ID).Scan(&tx))
	req, err := http.NewRequest("POST", server.URL+"/__sim/transactions/"+tx+"/CONFIRMED", nil)
	require.NoError(t, err)
	req.Header.Set("X-MerchantId", payment.LocalSimulatorMerchant)
	req.Header.Set("X-Secret", business.Checkout.Secret)
	response, err := server.Client().Do(req)
	require.NoError(t, err)
	response.Body.Close()
	require.Equal(t, 200, response.StatusCode)
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		var count int
		require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM access_periods WHERE source_order=$1`, quote.ID).Scan(&count))
		if count == 1 {
			break
		}
		select {
		case <-deadline.C:
			var reasons string
			require.NoError(t, f.f.DB.QueryRow(`SELECT COALESCE(string_agg(DISTINCT safe_error,','),'none') FROM payment_inbox`).Scan(&reasons))
			t.Fatalf("financial workers did not allocate paid source; safe inbox reasons=%s", reasons)
		case <-tick.C:
		}
	}
	for range 2 {
		status, raw, _ = request("POST", "/api/user/orders/"+quote.ID+"/pay", quote.Purchased.SnapshotHash, cookie)
		require.Equal(t, 200, status, string(raw))
	}
	var events, periods int
	var state, job string
	var amount int64
	require.NoError(t, f.f.DB.QueryRow(`SELECT (SELECT count(*) FROM financial_events WHERE order_id=$1),(SELECT count(*) FROM access_periods WHERE source_order=$1),(SELECT status FROM orders WHERE id=$1),(SELECT state FROM fulfillment_jobs WHERE order_id=$1),(SELECT amount_minor FROM financial_events WHERE order_id=$1)`, quote.ID).Scan(&events, &periods, &state, &job, &amount))
	require.Equal(t, 1, events)
	require.Equal(t, 1, periods)
	require.EqualValues(t, 24900, amount)
	require.Equal(t, "access_pending", state)
	require.Equal(t, "allocated", job)
	status, raw, _ = request("GET", "/api/user/me", "", cookie)
	require.Equal(t, 200, status, string(raw))
	require.Contains(t, string(raw), `"has_active_vpn":false`)
	status, raw, _ = request("GET", "/api/user/orders/"+quote.ID, "", cookie)
	require.Equal(t, 200, status, string(raw))
	require.NotContains(t, string(raw), `"access_state":"active"`)
	// No native proof is invented to enable a cheap addon against provisional dates.
	var period string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM access_periods WHERE source_order=$1`, quote.ID).Scan(&period))
	addon, _ := json.Marshal(orderdto.Request{SchemaVersion: 1, OwnerRef: owner, Kind: "device_extension", ProductRef: period, Quantity: 1, Currency: "RUB", Revision: 1})
	status, _, _ = request("POST", "/api/user/orders/quote", string(addon), cookie)
	require.Equal(t, 404, status)
}
func TestCanonicalFinanceSQLConcurrentApplicationReusesPaidSource(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	offer := seedCanonicalMonthly(t, f, f.now)
	a, err := v1candidate.NewPeriodAllocator(t.Context(), f.f.DB, func() time.Time { return f.now }, nil, nil)
	require.NoError(t, err)
	policy := businessFixturePolicy()
	drafts, err := v1candidate.NewDraftStore(t.Context(), f.f.DB, v1candidate.DraftPolicy{TTL: time.Minute, Limits: policy.Limits, DataPolicyRef: policy.DataPolicyRef}, func() time.Time { return f.now })
	require.NoError(t, err)
	reads, err := v1candidate.NewOrderReads(a, drafts)
	require.NoError(t, err)
	quotes, err := v1candidate.NewPurchaseQuotes(reads)
	require.NoError(t, err)
	ctx := actor.WithContext(t.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: f.f.OtherOwner})
	quote, err := quotes.Select(ctx, f.f.OtherOwner, "web", orderdto.Request{SchemaVersion: 1, OwnerRef: f.f.OtherOwner, Kind: "ordinary_period", ProductRef: offer, Quantity: 4, Currency: "RUB", Revision: 1}, "")
	require.NoError(t, err)
	seedCanonicalPaidJob(t, f, quote, f.f.OtherOwner)
	worker, err := v1candidate.NewPaidApplicationWorker(a, 10, "fixture-paid-worker")
	require.NoError(t, err)
	require.ErrorIs(t, worker.Run(t.Context()), actor.ErrForbidden)
	limited, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	bound := actor.WithContext(limited, actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: "fixture-paid-worker"})
	var wg sync.WaitGroup
	gate := make(chan struct{})
	out := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); <-gate; out <- worker.Run(bound) }()
	}
	close(gate)
	wg.Wait()
	close(out)
	for err := range out {
		require.NoError(t, err)
	}
	var count int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM access_periods WHERE source_order=$1`, quote.ID).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, worker.Run(bound))
	// Dispatch addon jobs against a controlled already-active paid SQL fixture.
	// This fixture is not proof of a physically applied native device limit.
	var stored []byte
	require.NoError(t, f.f.DB.QueryRow(`SELECT snapshot FROM orders WHERE id=$1`, f.f.Order).Scan(&stored))
	var snap orderdraft.Snapshot
	require.NoError(t, json.Unmarshal(stored, &snap))
	_, err = f.f.DB.Exec(`INSERT INTO inbound_policy_checks VALUES($1,'owned-lab','clear','synthetic_only','synthetic_only',$2,$3,1)`, snap.Terms.PolicyHash, f.now, f.now.Add(time.Hour))
	require.NoError(t, err)
	self := actor.WithContext(t.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: f.f.Owner})
	addon, err := quotes.Select(self, f.f.Owner, "web", orderdto.Request{SchemaVersion: 1, OwnerRef: f.f.Owner, Kind: "device_extension", ProductRef: f.f.Period, Quantity: 1, Currency: "RUB", Revision: 1}, "")
	require.NoError(t, err)
	require.EqualValues(t, 52, addon.AmountMinor)
	seedCanonicalPaidJob(t, f, addon, f.f.Owner)
	require.NoError(t, worker.Run(bound))
	require.NoError(t, worker.Run(bound))
	var quantity int64
	var ends time.Time
	require.NoError(t, f.f.DB.QueryRow(`SELECT quantity,ends_at FROM device_extensions WHERE source_order=$1`, addon.ID).Scan(&quantity, &ends))
	require.EqualValues(t, 1, quantity)
	require.True(t, ends.Equal(f.f.Now.Add(24*time.Hour)))
}

func seedCanonicalPaidJob(t *testing.T, f *canonicalAuthFixture, quote orderdto.ReadView, owner string) {
	t.Helper()
	attempt, event := uuid.NewString(), uuid.NewString()
	_, err := f.f.DB.Exec(`INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,state) VALUES($1,$2,$3,'fixture','fixture','terminal')`, attempt, quote.ID, owner)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at,applied_at) VALUES($1,$2,$3,$4,'paid',$5,'RUB',$6,'{"fixture":true}','fixture',$7,$7,$7)`, event, quote.ID, owner, attempt, quote.AmountMinor, "fixture/"+event, f.now)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`INSERT INTO fulfillment_jobs(order_id,user_id,paid_event_id,state,created_at,updated_at) VALUES($1,$2,$3,'pending',$4,$4)`, quote.ID, owner, event, f.now)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`UPDATE orders SET status='paid' WHERE id=$1`, quote.ID)
	require.NoError(t, err)

}

func TestCanonicalFinanceSchedulerCancellationDrainsUnderRace(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	entered := make(chan struct{})
	var once sync.Once
	require.NoError(t, f.startup.scheduler.SetR1Finance(func(ctx context.Context) error { once.Do(func() { close(entered) }); <-ctx.Done(); return ctx.Err() }))
	root, cancel := context.WithCancel(t.Context())
	defer cancel()
	require.NoError(t, f.startup.scheduler.StartR1(root))
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("finance loop did not start")
	}
	cancel()
	drain, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	require.NoError(t, f.startup.scheduler.Drain(drain))
}

func TestCanonicalFinanceSQLBypassJobUsesBoundLedger(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	_, err := f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=clock_timestamp()-interval '2 minutes';UPDATE sales_policy SET mode='open',revision=revision+1`)
	require.NoError(t, err)
	seedCanonicalMonthly(t, f, f.now)
	groups, _ := json.Marshal([]string{uuid.NewString()})
	hash := sha256.Sum256(groups)
	pack := uuid.NewString()
	_, err = f.f.DB.Exec(`INSERT INTO bypass_packages(id,revision,bytes,price_minor,currency,rounding_policy,psp_minimum_minor,squad_uuids,sale_state) VALUES($1,1,10000000000,1000,'RUB','half_up',100,$2,'available');`, pack, string(groups))
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`UPDATE inbound_guard_state SET bypass_hash=$1`, hex.EncodeToString(hash[:]))
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`UPDATE inbound_policy_checks SET bypass_hash=$1 WHERE bypass_hash='owned-lab'`, hex.EncodeToString(hash[:]))
	require.NoError(t, err)
	sim, err := payment.NewLocalPlategaSimulator(strings.Repeat("s", 40))
	require.NoError(t, err)
	server := httptest.NewServer(sim.Handler())
	defer server.Close()
	policy := businessFixturePolicy()
	policy.Checkout = localCheckoutFixture(server.URL)
	policy.Checkout.Workers = financeFixturePolicy()
	cfg := f.cfg
	cfg.Business = policy
	started, err := NewStartup(t.Context(), cfg)
	require.NoError(t, err)
	defer started.close()
	_, err = f.f.DB.Exec(`UPDATE bypass_admin_config SET enabled=true WHERE singleton`)
	require.NoError(t, err)
	drafts, err := v1candidate.NewDraftStore(t.Context(), started.db, v1candidate.DraftPolicy{TTL: time.Minute, Limits: launchLimits(policy.Limits), DataPolicyRef: policy.DataPolicyRef}, func() time.Time { return f.now })
	require.NoError(t, err)
	reads, err := v1candidate.NewOrderReads(started.auth.allocator, drafts)
	require.NoError(t, err)
	quotes, err := v1candidate.NewPurchaseQuotes(reads)
	require.NoError(t, err)
	var buyerState string
	var bypassEnabled, packageAvailable bool
	require.NoError(t, f.f.DB.QueryRow(`SELECT access_state FROM users WHERE id=$1`, f.f.OtherOwner).Scan(&buyerState))
	require.NoError(t, f.f.DB.QueryRow(`SELECT enabled FROM bypass_admin_config WHERE singleton`).Scan(&bypassEnabled))
	require.NoError(t, f.f.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM bypass_packages WHERE id=$1 AND sale_state='available')`, pack).Scan(&packageAvailable))
	self := actor.WithContext(t.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: f.f.OtherOwner})
	quote, err := quotes.Select(self, f.f.OtherOwner, "web", orderdto.Request{SchemaVersion: 1, OwnerRef: f.f.OtherOwner, Kind: "bypass_pack", ProductRef: pack, Quantity: 1, Currency: "RUB", Revision: 1}, "")
	require.NoError(t, err, "buyer=%s bypass_enabled=%v package_available=%v", buyerState, bypassEnabled, packageAvailable)
	seedCanonicalPaidJob(t, f, quote, f.f.OtherOwner)
	require.NoError(t, started.auth.finance(t.Context()))
	require.NoError(t, started.auth.finance(t.Context()))
	var count int
	var credited, used, generation int64
	var closed bool
	var job, status string
	require.NoError(t, f.f.DB.QueryRow(`SELECT (SELECT count(*) FROM bypass_grants WHERE source_order=$2),credited_bytes,billable_used_bytes,quota_generation,generation_closed,(SELECT state FROM fulfillment_jobs WHERE order_id=$2),(SELECT status FROM orders WHERE id=$2) FROM bypass_accounts WHERE user_id=$1`, f.f.OtherOwner, quote.ID).Scan(&count, &credited, &used, &generation, &closed, &job, &status))
	require.Equal(t, 1, count)
	require.EqualValues(t, 10_000_000_000, credited)
	require.Zero(t, used)
	require.Zero(t, generation)
	require.True(t, closed)
	require.Equal(t, "allocated", job)
	require.Equal(t, "access_pending", status, "credit is not proof of native access")
}
