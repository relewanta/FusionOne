package r1profile

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/payment"
)

func TestCanonicalSubscriptionCheckoutSQLHTTP(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	ctx := t.Context()
	_, err := f.f.DB.Exec(`UPDATE sales_policy SET mode='open',revision=revision+1`)
	require.NoError(t, err)
	offer := seedCanonicalMonthly(t, f, f.now)
	sim, err := payment.NewLocalPlategaSimulator(strings.Repeat("s", 40))
	require.NoError(t, err)
	var creates atomic.Int32
	sandbox := sim.Handler()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/transaction/process" {
			creates.Add(1)
		}
		sandbox.ServeHTTP(w, r)
	}))
	defer provider.Close()

	c := f.auth
	c.SnapshotRestore = true
	allocator, err := v1candidate.NewPeriodAllocator(ctx, f.startup.db, c.Now, nil, nil)
	require.NoError(t, err)
	ingress, err := NewCanonicalIngress(ctx, f.startup.db, allocator, c)
	require.NoError(t, err)
	business := businessFixturePolicy()
	business.Checkout = localCheckoutFixture(provider.URL)
	business.Checkout.Capabilities.PaymentMethods = []int{2, 11, 13}
	require.NoError(t, ingress.bindBusiness(ctx, business))
	f.startup.ingress = ingress.Handler()
	cookie, _ := f.mini(t, 56912)
	var owner string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=56912`).Scan(&owner))
	acceptPurchaseLegal(t, f, offer, f.now, recorderCanonicalRequest(f), cookie)
	_, err = f.f.DB.Exec(`INSERT INTO promo_definitions(code,kind,reward,max_uses,only_new,terms)
 VALUES('CHECKOUT20','discount',20,2,false,$1)`, `{"tariff_ids":["`+offer+`"]}`)
	require.NoError(t, err)
	promo := f.request("POST", "/api/user/promo", `{"code":"CHECKOUT20"}`, cookie)
	require.Equal(t, 200, promo.Code, promo.Body.String())
	var grant struct {
		Ref string `json:"grant_ref"`
	}
	require.NoError(t, json.Unmarshal(promo.Body.Bytes(), &grant))
	require.NotEmpty(t, grant.Ref)
	options := f.request("GET", "/api/user/order-options", "", cookie)
	require.Equal(t, 200, options.Code, options.Body.String())
	require.Contains(t, options.Body.String(), `"payment_methods":[{"id":2`)
	require.Contains(t, options.Body.String(), `{"id":11`)
	require.Contains(t, options.Body.String(), `{"id":13`)
	selection, _ := json.Marshal(orderdto.Request{SchemaVersion: 1, OwnerRef: owner, Kind: "ordinary_period", ProductRef: offer, Quantity: 3, Currency: "RUB", Revision: 1})
	preview := f.request("POST", "/api/user/orders/preview", string(selection), cookie)
	require.Equal(t, 200, preview.Code, preview.Body.String())
	var estimate v1candidate.PurchasePreview
	require.NoError(t, json.Unmarshal(preview.Body.Bytes(), &estimate))
	require.EqualValues(t, 15920, estimate.AmountMinor)
	require.Equal(t, grant.Ref, estimate.DiscountGrantRef)
	require.Zero(t, creates.Load())

	readOrder := func(response *httptest.ResponseRecorder, status int) orderdto.ReadView {
		t.Helper()
		require.Equal(t, status, response.Code, response.Body.String())
		var view orderdto.ReadView
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &view))
		return view
	}
	request := func(path, body string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Host = "my.example.test"
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(cookie)
		for key, value := range headers {
			req.Header.Set(key, value)
		}
		w := httptest.NewRecorder()
		f.startup.handler().ServeHTTP(w, req)
		return w
	}
	confirm := func(key string, method int) orderdto.ReadView {
		t.Helper()
		return readOrder(request("/api/user/orders/quote", string(selection), map[string]string{
			"Idempotency-Key": key, "X-Fusion-Payment-Method": strconv.Itoa(method),
			"X-Fusion-Discount-Grant": grant.Ref, "X-Fusion-Amount-Minor": strconv.FormatInt(estimate.AmountMinor, 10),
		}), http.StatusCreated)
	}
	pay := func(quote orderdto.ReadView) orderdto.ReadView {
		t.Helper()
		return readOrder(request("/api/user/orders/"+quote.ID+"/pay", "", map[string]string{"If-Match": quote.Purchased.SnapshotHash}), http.StatusOK)
	}
	current := func() orderdto.ReadView {
		t.Helper()
		return readOrder(f.request("GET", "/api/user/orders/current-subscription", "", cookie), http.StatusOK)
	}
	key := uuid.NewString()
	first := confirm(key, 2)
	require.Zero(t, creates.Load())
	require.Empty(t, current().ID)
	firstInvoice := pay(first)
	require.Equal(t, "pending", firstInvoice.Status)
	require.NotEmpty(t, firstInvoice.PaymentURL)
	require.Equal(t, first.ID, confirm(key, 2).ID)
	require.Equal(t, firstInvoice.PaymentURL, pay(first).PaymentURL)
	require.EqualValues(t, 1, creates.Load())

	next := confirm(uuid.NewString(), 11)
	require.NotEqual(t, first.ID, next.ID)
	require.Equal(t, firstInvoice.PaymentURL, current().PaymentURL)
	next = pay(next)
	require.EqualValues(t, 2, creates.Load())
	require.Equal(t, 11, next.PaymentMethod)
	require.Equal(t, next.PaymentURL, current().PaymentURL)
	require.NotEqual(t, firstInvoice.PaymentURL, next.PaymentURL)

	old := readOrder(f.request("GET", "/api/user/orders/"+first.ID, "", cookie), http.StatusOK)
	require.True(t, old.Superseded)
	require.Empty(t, old.PaymentURL)
	another, _ := f.mini(t, 56913)
	require.Equal(t, http.StatusNotFound, f.request("GET", "/api/user/orders/"+first.ID, "", another).Code)
}
