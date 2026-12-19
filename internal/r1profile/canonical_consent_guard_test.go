package r1profile

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/payment"
)

func recorderCanonicalRequest(f *canonicalAuthFixture) canonicalRequest {
	return func(method, path, body string, cookie *http.Cookie) (int, []byte, []*http.Cookie) {
		w := f.request(method, path, body, cookie)
		return w.Code, w.Body.Bytes(), w.Result().Cookies()
	}
}

// Positive purchase fixtures explicitly publish synthetic legal data, configure
// NO trial, and accept it through the real HTTP consumer before submitting orders.
func seedPurchaseLegal(t *testing.T, f *canonicalAuthFixture, offer string, at time.Time) v1candidate.LegalPublication {
	t.Helper()
	clock := func() time.Time { return at.UTC().Truncate(time.Microsecond) }
	arc, err := v1candidate.NewLegalArchive(t.Context(), f.f.DB, clock, canonicalLegalFixtureAuthority{})
	require.NoError(t, err)
	if pub, e := arc.Current(t.Context()); e == nil {
		return pub
	}
	ctx := actor.WithContext(t.Context(), actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "fixture-owner", Role: "admin"})
	b := v1candidate.LegalBundle{Seller: v1candidate.LegalSeller{Name: "SYNTHETIC PURCHASE SELLER", Form: "self_employed", Contact: "fixture@example.test", SettlementProcess: "SYNTHETIC settlement", ManualRefundProcess: "SYNTHETIC refund", ApprovalRef: "fixture_purchase_legal"}, Terms: "SYNTHETIC purchase terms", Rules: "SYNTHETIC rules", Privacy: "SYNTHETIC privacy"}
	pub, err := arc.Publish(ctx, v1candidate.LegalPublishCommand{ID: uuid.NewString(), Reason: "fixture_purchase_approval"}, b)
	require.NoError(t, err)
	reader, err := v1candidate.NewCatalogReader(t.Context(), f.f.DB)
	require.NoError(t, err)
	terms, err := reader.Select(t.Context(), offer)
	require.NoError(t, err)
	a, err := v1candidate.NewPeriodAllocator(t.Context(), f.f.DB, clock, nil, nil)
	require.NoError(t, err)
	r, err := v1candidate.NewBenefitRuntime(a, canonicalLegalFixtureAuthority{}, "fixture-purchase-consent", time.Second)
	require.NoError(t, err)
	require.NoError(t, r.Configure(ctx, uuid.NewString(), "fixture_no_trial", 0, v1candidate.BenefitConfiguration{LegalVersion: pub.Version, TrialEnabled: false, TrialDays: 0, Policy: terms.Snapshot().Policy}))
	return pub
}
func acceptPurchaseLegal(t *testing.T, f *canonicalAuthFixture, offer string, at time.Time, request canonicalRequest, cookie *http.Cookie) {
	t.Helper()
	pub := seedPurchaseLegal(t, f, offer, at)
	body, _ := json.Marshal(map[string]string{"version": pub.Version, "source": "web"})
	code, raw, _ := request("POST", "/api/user/agreements/accept", string(body), cookie)
	require.Equal(t, 200, code, string(raw))
}

func TestCanonicalConsentGuardMainSQLQuotePayRevisionAndPriorMoney(t *testing.T) {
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
	bj, _ := json.Marshal(business)
	request := startCanonicalProcess(t, f, []string{"R1_BUSINESS_POLICY=" + string(bj), "R1_PLATEGA_SIMULATOR_SECRET=" + business.Checkout.Secret})
	login, _ := json.Marshal(map[string]string{"initData": signedCanonicalAssertion(f.auth.Config.BotToken, 96001, time.Now().Add(-time.Second))})
	code, raw, cookies := request("POST", "/api/auth/telegram/miniapp", string(login), nil)
	require.Equal(t, 200, code, string(raw))
	cookie := cookies[0]
	var owner string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=96001`).Scan(&owner))
	selection, _ := json.Marshal(orderdto.Request{SchemaVersion: 1, OwnerRef: owner, Kind: "ordinary_period", ProductRef: offer, Quantity: 3, Currency: "RUB", Revision: 1})
	code, _, _ = request("POST", "/api/user/orders/quote", string(selection), cookie)
	require.Equal(t, 503, code, "unpublished legal bytes cannot permit purchase")
	pub := seedPurchaseLegal(t, f, offer, time.Now())
	code, raw, _ = request("POST", "/api/user/orders/quote", string(selection), cookie)
	require.Equal(t, 403, code, string(raw))
	require.Contains(t, string(raw), "agreements_required")
	code, _, _ = request("POST", "/api/user/orders/"+uuid.NewString()+"/pay", strings.Repeat("a", 64), cookie)
	require.Equal(t, 403, code)
	var count int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM orders WHERE user_id=$1`, owner).Scan(&count))
	require.Zero(t, count)
	acceptPurchaseLegal(t, f, offer, time.Now(), request, cookie)
	code, raw, _ = request("POST", "/api/user/orders/quote", string(selection), cookie)
	require.Equal(t, 201, code, string(raw))
	var quote orderdto.ReadView
	require.NoError(t, json.Unmarshal(raw, &quote))
	arc, err := v1candidate.NewLegalArchive(t.Context(), f.f.DB, func() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }, canonicalLegalFixtureAuthority{})
	require.NoError(t, err)
	bundle, _, err := arc.Revision(t.Context(), pub.Version)
	require.NoError(t, err)
	ownerCtx := actor.WithContext(t.Context(), actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "fixture-owner", Role: "admin"})
	publish := func(expected int64) v1candidate.LegalPublication {
		bundle.Terms += " new edition"
		p, e := arc.Publish(ownerCtx, v1candidate.LegalPublishCommand{ID: uuid.NewString(), Reason: "fixture_new_edition", ExpectedRevision: expected}, bundle)
		require.NoError(t, e)
		return p
	}
	next := publish(1)
	code, _, _ = request("POST", "/api/user/orders/quote", string(selection), cookie)
	require.Equal(t, 403, code)
	code, _, _ = request("POST", "/api/user/orders/"+quote.ID+"/pay", quote.Purchased.SnapshotHash, cookie)
	require.Equal(t, 403, code)
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM payment_attempts WHERE order_id=$1`, quote.ID).Scan(&count))
	require.Zero(t, count)
	acceptPurchaseLegal(t, f, offer, time.Now(), request, cookie)
	code, raw, _ = request("POST", "/api/user/orders/"+quote.ID+"/pay", quote.Purchased.SnapshotHash, cookie)
	require.Equal(t, 200, code, string(raw))
	var admitted string
	require.NoError(t, f.f.DB.QueryRow(`SELECT safe_diff->>'legal_version' FROM admin_audit WHERE action='sales_create_admitted' AND safe_diff->>'OrderID'=$1`, quote.ID).Scan(&admitted))
	require.Equal(t, next.Version, admitted)
	_ = publish(2)
	code, _, _ = request("POST", "/api/user/orders/"+quote.ID+"/pay", quote.Purchased.SnapshotHash, cookie)
	require.Equal(t, 403, code)
	for _, path := range []string{"/api/user/orders/" + quote.ID, "/api/user/conditions", "/api/user/devices"} {
		code, raw, _ = request("GET", path, "", cookie)
		require.Equal(t, 200, code, string(raw))
	}
	// Already admitted money is an obligation, even after the next publication.
	var tx string
	require.NoError(t, f.f.DB.QueryRow(`SELECT external_tx FROM payment_attempts WHERE order_id=$1`, quote.ID).Scan(&tx))
	req, err := http.NewRequest("POST", server.URL+"/__sim/transactions/"+tx+"/CONFIRMED", nil)
	require.NoError(t, err)
	req.Header.Set("X-MerchantId", payment.LocalSimulatorMerchant)
	req.Header.Set("X-Secret", business.Checkout.Secret)
	res, err := server.Client().Do(req)
	require.NoError(t, err)
	res.Body.Close()
	require.Equal(t, 200, res.StatusCode)
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM access_periods WHERE source_order=$1`, quote.ID).Scan(&count))
		if count == 1 {
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("current consent guard blocked an existing payment obligation")
		case <-tick.C:
		}
	}
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM financial_events WHERE order_id=$1 AND kind='paid'`, quote.ID).Scan(&count))
	require.Equal(t, 1, count)
}
