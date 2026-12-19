package r1profile

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/payment"
)

func TestSnapshotCheckoutCanonicalSQLHTTPWithoutExternalRecovery(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	f.now = time.Now().UTC().Truncate(time.Second)
	f.cfg.Auth.Now = func() time.Time { return f.now }
	f.cfg.Auth.SnapshotRestore = true
	_, err := f.f.DB.Exec(`UPDATE security_recovery_state SET restore_completed_at=$1`, f.now.Add(-time.Minute))
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`UPDATE sales_policy SET mode='open',revision=revision+1`)
	require.NoError(t, err)
	sim, err := payment.NewLocalPlategaSimulator(strings.Repeat("s", 40))
	require.NoError(t, err)
	provider := httptest.NewServer(sim.Handler())
	t.Cleanup(provider.Close)
	policy := businessFixturePolicy()
	policy.Checkout = localCheckoutFixture(provider.URL)
	f.cfg.Business = policy
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, started.close()) })
	f.startup = started
	cookie, _ := f.mini(t, 97905)
	var owner string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=97905`).Scan(&owner))
	offer := seedCanonicalMonthly(t, f, f.now)
	acceptPurchaseLegal(t, f, offer, f.now, recorderCanonicalRequest(f), cookie)
	selection, _ := json.Marshal(orderdto.Request{SchemaVersion: 1, OwnerRef: owner, Kind: "ordinary_period", ProductRef: offer, Quantity: 4, Currency: "RUB", Revision: 1})
	w := f.request("POST", "/api/user/orders/quote", string(selection), cookie)
	require.Equal(t, 201, w.Code, w.Body.String())
	var quote orderdto.ReadView
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &quote))
	require.EqualValues(t, 24900, quote.AmountMinor)
	var moneyBefore int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM financial_events`).Scan(&moneyBefore))
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest("POST", "/api/user/orders/"+quote.ID+"/pay", nil)
		req.Host = "my.example.test"
		req.Header.Set("If-Match", quote.Purchased.SnapshotHash)
		req.AddCookie(cookie)
		out := httptest.NewRecorder()
		f.startup.handler().ServeHTTP(out, req)
		require.Equal(t, 200, out.Code, out.Body.String())
	}
	var attempts, money int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM payment_attempts WHERE order_id=$1`, quote.ID).Scan(&attempts))
	require.Equal(t, 1, attempts)
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM financial_events`).Scan(&money))
	require.Equal(t, moneyBefore, money, "invoice must not create a financial fact")
	w = f.request("POST", "/api/auth/logout", "{}", cookie)
	require.Equal(t, 200, w.Code, w.Body.String())
	var held bool
	require.NoError(t, f.f.DB.QueryRow(`SELECT recovery_hold FROM security_recovery_state`).Scan(&held))
	require.False(t, held)
}
