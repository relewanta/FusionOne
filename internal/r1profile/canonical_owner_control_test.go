package r1profile

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/auth"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/payment"
)

func TestCanonicalOwnerMainSQLPauseReplayRBACAndPendingObligations(t *testing.T) {
	// Actual main uses the owner-selected snapshot model, with local PSP only.
	f := newCanonicalAuthFixture(t)
	_, err := f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=clock_timestamp()-interval '2 minutes';UPDATE sales_policy SET mode='open',revision=revision+1`)
	require.NoError(t, err)
	offer := seedCanonicalMonthly(t, f, time.Now().UTC().Truncate(time.Microsecond))
	hash, err := bcrypt.GenerateFromPassword([]byte("fixture-pause-pass"), bcrypt.MinCost)
	require.NoError(t, err)
	var adminID int
	require.NoError(t, f.f.DB.QueryRow(`INSERT INTO admin_users(login,password_hash,role) VALUES('pause-owner',$1,'admin') RETURNING id`, string(hash)).Scan(&adminID))
	mfaSecret := seedEnabledStaffMFAFixture(t, f, adminID)
	sim, err := payment.NewLocalPlategaSimulator(strings.Repeat("s", 40))
	require.NoError(t, err)
	server := httptest.NewServer(sim.Handler())
	defer server.Close()
	business := businessFixturePolicy()
	business.Checkout = localCheckoutFixture(server.URL)
	business.Checkout.Workers = financeFixturePolicy()
	bj, _ := json.Marshal(business)
	request := startCanonicalProcess(t, f, []string{"R1_BUSINESS_POLICY=" + string(bj), "R1_PLATEGA_SIMULATOR_SECRET=" + business.Checkout.Secret})
	code, err := auth.TOTP(mfaSecret, time.Now().Unix()/30)
	require.NoError(t, err)
	loginBody, _ := json.Marshal(map[string]string{"login": "pause-owner", "password": "fixture-pause-pass", "code": code})
	status, raw, cookies := request("POST", "/api/admin/login", string(loginBody), nil)
	require.Equal(t, 200, status, string(raw))
	require.Len(t, cookies, 1)
	admin := cookies[0]
	assertion := signedCanonicalAssertion(f.auth.Config.BotToken, 91234, time.Now().Add(-time.Second))
	login, _ := json.Marshal(map[string]string{"initData": assertion})
	status, raw, cookies = request("POST", "/api/auth/telegram/miniapp", string(login), nil)
	require.Equal(t, 200, status, string(raw))
	user := cookies[0]
	var owner string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=91234`).Scan(&owner))
	acceptPurchaseLegal(t, f, offer, time.Now(), request, user)
	selection, _ := json.Marshal(orderdto.Request{SchemaVersion: 1, OwnerRef: owner, Kind: "ordinary_period", ProductRef: offer, Quantity: 3, Currency: "RUB", Revision: 1})
	newQuote := func() orderdto.ReadView {
		status, raw, _ := request("POST", "/api/user/orders/quote", string(selection), user)
		require.Equal(t, 201, status, string(raw))
		var q orderdto.ReadView
		require.NoError(t, json.Unmarshal(raw, &q))
		return q
	}
	before := newQuote()
	after := newQuote()
	status, raw, _ = request("POST", "/api/user/orders/"+before.ID+"/pay", before.Purchased.SnapshotHash, user)
	require.Equal(t, 200, status, string(raw))
	var revision int64
	require.NoError(t, f.f.DB.QueryRow(`SELECT revision FROM sales_policy WHERE scope='all'`).Scan(&revision))
	command := v1candidate.OwnerOperationCommand{ID: uuid.NewString(), Action: "sales_change", Scope: "all", Mode: "paused", Reason: "fixture_owner_pause", Revision: revision}
	body, _ := json.Marshal(command)
	status, _, _ = request("POST", "/api/admin/operations", string(body), user)
	require.Equal(t, 401, status)
	for range 2 {
		status, raw, _ = request("POST", "/api/admin/operations", string(body), admin)
		require.Equal(t, 200, status, string(raw))
	}
	var count int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM admin_audit WHERE id=$1 AND action='sales_policy_changed'`, command.ID).Scan(&count))
	require.Equal(t, 1, count)
	status, _, _ = request("POST", "/api/user/orders/"+after.ID+"/pay", after.Purchased.SnapshotHash, user)
	require.Equal(t, 409, status)
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM payment_attempts WHERE order_id=$1`, after.ID).Scan(&count))
	require.Zero(t, count)
	// Resume stays denied until native/routing readiness is actually verified.
	command.ID = uuid.NewString()
	command.Revision++
	command.Mode = "open"
	body, _ = json.Marshal(command)
	status, raw, _ = request("POST", "/api/admin/operations", string(body), admin)
	require.Equal(t, 409, status, string(raw))
	require.Contains(t, string(raw), `"error":"sales_configuration_unavailable"`)
	_, err = f.f.DB.Exec(`UPDATE admin_users SET role='moderator' WHERE login='pause-owner'`)
	require.NoError(t, err)
	command.ID = uuid.NewString()
	command.Mode = "paused"
	body, _ = json.Marshal(command)
	status, _, _ = request("POST", "/api/admin/operations", string(body), admin)
	require.Equal(t, 403, status)
	// The pause blocks new charges, not a pre-existing accepted paid obligation.
	var tx string
	require.NoError(t, f.f.DB.QueryRow(`SELECT external_tx FROM payment_attempts WHERE order_id=$1`, before.ID).Scan(&tx))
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
		require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM access_periods WHERE source_order=$1`, before.ID).Scan(&count))
		if count == 1 {
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("pause blocked an existing obligation")
		case <-tick.C:
		}
	}
}
func TestCanonicalOwnerSQLConcurrentProtectedLogoutsDoNotExhaustFencePool(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	cfg, vault, _ := newCanonicalVault(t)
	guard, err := cfg.guard(f.auth.Now)
	require.NoError(t, err)
	c := f.auth
	c.Guard = guard
	a, err := v1candidate.NewPeriodAllocator(t.Context(), f.startup.db, f.auth.Now, nil, nil)
	require.NoError(t, err)
	ingress, err := NewCanonicalIngress(t.Context(), f.startup.db, a, c)
	require.NoError(t, err)
	f.startup.ingress = ingress.Handler()
	cookies := []*http.Cookie{}
	for i := int64(0); i < 8; i++ {
		cookie, _ := f.mini(t, 92000+i)
		cookies = append(cookies, cookie)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	codes := make(chan int, 8)
	for _, cookie := range cookies {
		wg.Add(1)
		go func(cookie *http.Cookie) {
			defer wg.Done()
			<-start
			codes <- f.request("POST", "/api/auth/logout", "{}", cookie).Code
		}(cookie)
	}
	close(start)
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("protected logout exhausted primary connections")
	}
	close(codes)
	for code := range codes {
		require.Equal(t, 200, code)
	}
	var count int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM revoked_sessions`).Scan(&count))
	require.Equal(t, 8, count)
	vault.mu.Lock()
	require.Len(t, vault.objects, 8)
	vault.mu.Unlock()
	var held bool
	require.NoError(t, f.f.DB.QueryRow(`SELECT recovery_hold FROM security_recovery_state`).Scan(&held))
	require.False(t, held)
}
