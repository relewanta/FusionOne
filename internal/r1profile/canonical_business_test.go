package r1profile

import (
	"encoding/json"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"remnawave-fusion/internal/auth"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/payment"
	"strings"
	"testing"
	"time"
)

func TestCanonicalBusinessSQLLiveReadOnlyKeepsCheckoutClosed(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	c := f.auth
	c.SnapshotRestore = true
	copyConfig := *c.Config
	copyConfig.PlategaMID = payment.LocalSimulatorMerchant
	copyConfig.PlategaSecret = strings.Repeat("s", 40)
	c.Config = &copyConfig
	allocator, err := v1candidate.NewPeriodAllocator(t.Context(), f.startup.db, c.Now, nil, nil)
	require.NoError(t, err)
	ingress, err := NewCanonicalIngress(t.Context(), f.startup.db, allocator, c)
	require.NoError(t, err)
	policy := businessFixturePolicy()
	policy.Checkout = localCheckoutFixture("https://api.payplatform.cc")
	policy.Checkout.LiveReadOnly = true
	policy.Checkout.ExportRecovery = true
	policy.Checkout.Capabilities.Scope = "live_read_only"
	require.NoError(t, ingress.bindBusiness(t.Context(), policy))
	f.startup.ingress = ingress.Handler()
	cookie, _ := f.mini(t, 987654)
	offer := seedCanonicalMonthly(t, f, f.now)
	acceptPurchaseLegal(t, f, offer, f.now, recorderCanonicalRequest(f), cookie)
	w := f.request("GET", "/api/user/order-options", "", cookie)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"payments_available":false`)
	require.Contains(t, w.Body.String(), `"name":"На месяц"`, "purchase options include the real editor label for each catalog offer")
	bypass := f.request("GET", "/api/user/bypass", "", cookie)
	require.Equal(t, 200, bypass.Code, bypass.Body.String())
	require.Contains(t, bypass.Body.String(), `"enabled":false`)
	require.Contains(t, bypass.Body.String(), `"remaining_bytes":0`)
	w = f.request("POST", "/api/user/orders/"+uuid.NewString()+"/pay", "", cookie)
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	var attempts int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM payment_attempts WHERE provider='platega'`).Scan(&attempts))
	require.Zero(t, attempts)
}

func TestCanonicalBusinessTelegramLinkUsesRestoreSessionBinding(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	f.auth.Config.BotUsername = "FusionTestBot"
	allocator, err := v1candidate.NewPeriodAllocator(t.Context(), f.startup.db, f.auth.Now, nil, nil)
	require.NoError(t, err)
	ingress, err := NewCanonicalIngress(t.Context(), f.startup.db, allocator, f.auth)
	require.NoError(t, err)
	require.NoError(t, ingress.bindBusiness(t.Context(), businessFixturePolicy()))
	f.startup.ingress = ingress.Handler()
	cookie, _ := f.mini(t, 987653)
	w := f.request("GET", "/api/user/link/telegram", "", cookie)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var response struct {
		Link string `json:"link"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	require.Regexp(t, `^https://t\.me/FusionTestBot\?start=link_[0-9a-f]{32}$`, response.Link)
}

func TestCanonicalPublicGuidesReadCanonicalGuideArticles(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	articles := `[{"slug":"setup-phone","title":"Настройка телефона","summary":"Установка","category":"Мобильные","body":"Шаги настройки","published":true},{"slug":"draft","title":"Черновик","summary":"","category":"","body":"Не публиковать","published":false}]`
	_, err := f.f.DB.Exec(`UPDATE settings SET value=$1 WHERE key='guide_articles'`, articles)
	require.NoError(t, err)
	allocator, err := v1candidate.NewPeriodAllocator(t.Context(), f.startup.db, f.auth.Now, nil, nil)
	require.NoError(t, err)
	ingress, err := NewCanonicalIngress(t.Context(), f.startup.db, allocator, f.auth)
	require.NoError(t, err)
	f.startup.ingress = ingress.Handler()

	list := f.request("GET", "/api/web/guides", "")
	require.Equal(t, 200, list.Code, list.Body.String())
	require.Contains(t, list.Body.String(), `"slug":"setup-phone"`)
	require.NotContains(t, list.Body.String(), `"slug":"draft"`)
	guide := f.request("GET", "/api/web/guides/setup-phone", "")
	require.Equal(t, 200, guide.Code, guide.Body.String())
	require.Contains(t, guide.Body.String(), `"body":"Шаги настройки"`)
	require.Equal(t, 404, f.request("GET", "/api/web/guides/draft", "").Code)
}

func businessFixturePolicy() *BusinessConfig {
	return &BusinessConfig{QuoteTTL: "1m", DataPolicyRef: "owned-lab-no-external-proof", Limits: orderdraft.Limits{DeviceMaximumKnown: true, PSPMaximumKnown: true, DeviceMaximum: 20, PSPMaximumMinor: 1000000, DeviceEvidenceRef: "local-simulation-only", PSPEvidenceRef: "local-simulation-only"}}
}
func TestCanonicalBusinessConfig(t *testing.T) {
	for _, raw := range []string{`{}`, `null`, `{"quote_ttl":"0s","data_policy_ref":"fixture"}`, `{"quote_ttl":"1m","data_policy_ref":"fixture","quote_ttl":"2m"}`, `{"quote_ttl":"1m","data_policy_ref":"fixture","price":1}`} {
		_, err := parseBusinessConfig(raw)
		require.ErrorIs(t, err, ErrStartup)
	}
	raw, err := json.Marshal(businessFixturePolicy())
	require.NoError(t, err)
	c, err := parseBusinessConfig(string(raw))
	require.NoError(t, err)
	require.Equal(t, businessFixturePolicy(), c)
}

func TestDisabledBusinessPolicyFixtureParsesButKeepsSalesClosed(t *testing.T) {
	raw := `{"quote_ttl":"1m","limits":{"DeviceMaximumKnown":false,"PSPMaximumKnown":false,"DeviceMaximum":0,"PSPMaximumMinor":0,"DeviceEvidenceRef":"","PSPEvidenceRef":""},"data_policy_ref":"fixture-only","stock_credential_reissue":false}`
	policy, err := parseBusinessConfig(string(raw))
	require.NoError(t, err)
	require.Nil(t, policy.Publication)
	require.Nil(t, policy.ApprovedLegal)
	require.Nil(t, policy.Checkout)
	require.False(t, policy.Limits.DeviceMaximumKnown)
	require.False(t, policy.Limits.PSPMaximumKnown)
	require.False(t, businessCapabilitiesKnown(policy))
}

func seedCanonicalMonthly(t *testing.T, f *canonicalAuthFixture, now time.Time) string {
	t.Helper()
	p, err := catalog.NewPolicy(catalog.ServerPolicy{ID: uuid.NewString(), Revision: 1, IncludedDevices: 3, SquadUUIDs: []string{uuid.NewString()}})
	require.NoError(t, err)
	groups, _ := json.Marshal(map[string]any{"squad_uuids": p.Snapshot().SquadUUIDs})
	_, err = f.f.DB.Exec(`INSERT INTO product_policy VALUES($1,true,1,3,$2)`, p.Snapshot().ID, string(groups))
	require.NoError(t, err)
	offer := uuid.NewString()
	_, err = f.f.DB.Exec(`INSERT INTO tariffs VALUES($1,$2,30,19900,3,'{"rate_minor":5000,"basis_seconds":2592000,"psp_minimum_minor":1,"rounding_policy":"half_up"}','RUB','available',1)`, offer, p.Snapshot().ID)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`INSERT INTO tariff_editor_fields(tariff_id,display_name,sort_order) VALUES($1,'На месяц',30)`, offer)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`INSERT INTO inbound_guard_state VALUES(true,'owned-lab', $1,1)`, now)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`INSERT INTO inbound_policy_checks VALUES($1,'owned-lab','clear','synthetic_only','synthetic_only',$2,$3,1)`, p.Hash(), now, now.Add(time.Hour))
	require.NoError(t, err)
	return offer
}

func TestCanonicalPurchaseOptionsFollowTariffEditorOrder(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	f.cfg.Business = businessFixturePolicy()
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	defer started.close()
	f.startup = started

	shortID := seedCanonicalMonthly(t, f, f.now)
	longID := uuid.NewString()
	var policyID string
	require.NoError(t, f.f.DB.QueryRow(`SELECT policy_id::text FROM tariffs WHERE id=$1`, shortID).Scan(&policyID))
	_, err = f.f.DB.Exec(`INSERT INTO tariffs VALUES($1,$2,365,179000,3,'{"rate_minor":5000,"basis_seconds":2592000,"psp_minimum_minor":1,"rounding_policy":"half_up"}','RUB','available',1)`, longID, policyID)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`INSERT INTO tariff_editor_fields(tariff_id,display_name,sort_order) VALUES($1,'Long plan',10)`, longID)
	require.NoError(t, err)

	cookie, _ := f.mini(t, 56789)
	w := f.request("GET", "/api/user/order-options", "", cookie)
	require.Equal(t, 200, w.Code, w.Body.String())
	var response struct {
		Offers []struct {
			ID           string `json:"id"`
			Name         string `json:"name"`
			DurationDays int64  `json:"duration_days"`
			BaseMinor    int64  `json:"base_minor"`
		} `json:"offers"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	require.Len(t, response.Offers, 2)
	require.Equal(t, []string{longID, shortID}, []string{response.Offers[0].ID, response.Offers[1].ID})
	require.Equal(t, []string{"Long plan", "На месяц"}, []string{response.Offers[0].Name, response.Offers[1].Name})
	require.Equal(t, []int64{365, 30}, []int64{response.Offers[0].DurationDays, response.Offers[1].DurationDays})
	require.Equal(t, []int64{179000, 19900}, []int64{response.Offers[0].BaseMinor, response.Offers[1].BaseMinor})
}

func TestCanonicalBusinessSQLQuoteOwnershipUnknownLimitsAndRestart(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	f.cfg.Business = businessFixturePolicy()
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	defer started.close()
	f.startup = started
	offer := seedCanonicalMonthly(t, f, f.now)
	cookie, _ := f.mini(t, 56789)
	var owner string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=56789`).Scan(&owner))
	require.Equal(t, 401, f.request("GET", "/api/user/conditions", "").Code)
	w := f.request("GET", "/api/user/order-options", "", cookie)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"payments_available":false`)
	acceptPurchaseLegal(t, f, offer, f.now, recorderCanonicalRequest(f), cookie)
	selectBody, _ := json.Marshal(orderdto.Request{SchemaVersion: 1, OwnerRef: owner, Kind: "ordinary_period", ProductRef: offer, Quantity: 4, Currency: "RUB", Revision: 1})
	w = f.request("POST", "/api/user/orders/quote", string(selectBody), cookie)
	require.Equal(t, 201, w.Code, w.Body.String())
	var quote orderdto.ReadView
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &quote))
	require.EqualValues(t, 24900, quote.AmountMinor)
	require.EqualValues(t, 30, quote.Purchased.DurationDays)
	require.EqualValues(t, 5000, quote.Purchased.SeatRateMinor)
	saved := f.request("GET", "/api/user/orders/"+quote.ID, "", cookie)
	require.Equal(t, 200, saved.Code, saved.Body.String())
	// Account payment history and status are backed by the same owner-scoped R1
	// order/attempt ledger as checkout; these compatibility endpoints must not
	// fall through to the legacy payments table.
	history := f.request("GET", "/api/user/payments", "", cookie)
	require.Equal(t, 200, history.Code, history.Body.String())
	require.Contains(t, history.Body.String(), `"id":"`+quote.ID+`"`)
	status := f.request("GET", "/api/user/payments/"+quote.ID, "", cookie)
	require.Equal(t, 200, status.Code, status.Body.String())
	require.Contains(t, status.Body.String(), `"amount":"249.00"`)
	other, _ := f.mini(t, 56790)
	acceptPurchaseLegal(t, f, offer, f.now, recorderCanonicalRequest(f), other)
	require.Equal(t, 404, f.request("GET", "/api/user/orders/"+quote.ID, "", other).Code)
	require.Equal(t, 404, f.request("GET", "/api/user/payments/"+quote.ID, "", other).Code)
	injected := strings.TrimSuffix(string(selectBody), "}") + `,"amount_minor":1}`
	require.Equal(t, 400, f.request("POST", "/api/user/orders/quote", injected, cookie).Code)
	_, err = f.f.DB.Exec(`UPDATE tariffs SET base_price_minor=29900,revision=2 WHERE id=$1`, offer)
	require.NoError(t, err)
	restarted, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	defer restarted.close()
	f.startup = restarted
	w = f.request("GET", "/api/user/orders/"+quote.ID, "", cookie)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, saved.Body.String(), w.Body.String())
	// A session is never enough after current primary revocation.
	_, err = f.f.DB.Exec(`UPDATE users SET access_state='banned',disabled_reason='fixture' WHERE id=$1`, owner)
	require.NoError(t, err)
	require.Equal(t, 401, f.request("GET", "/api/user/orders", "", cookie).Code)
	// Unknown capability does not inherit the tested fixture's limits.
	f.cfg.Business = &BusinessConfig{QuoteTTL: "1m", DataPolicyRef: "owned-lab"}
	closed, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	defer closed.close()
	f.startup = closed
	var otherID string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=56790`).Scan(&otherID))
	unknownBody, _ := json.Marshal(orderdto.Request{SchemaVersion: 1, OwnerRef: otherID, Kind: "ordinary_period", ProductRef: offer, Quantity: 4, Currency: "RUB", Revision: 1})
	require.Equal(t, 503, f.request("POST", "/api/user/orders/quote", string(unknownBody), other).Code)
	report := closed.checkReadiness(t.Context())
	require.False(t, report.Checks["business_policy"])
	require.True(t, report.Checks["authentication"])
}

func TestCanonicalBusinessSQLAddonUsesPurchasedRateAndEnd(t *testing.T) {
	f := newCanonicalAuthFixture(t, 3)
	f.cfg.Business = businessFixturePolicy()
	f.auth.Now = func() time.Time { return f.now }
	f.cfg.Auth = &f.auth
	// Unit-controlled SQL quote clock; production TransitionProcessor deliberately
	// binds PostgreSQL time, so do not override it through authentication config.
	allocator, err := v1candidate.NewPeriodAllocator(t.Context(), f.startup.db, f.auth.Now, nil, nil)
	require.NoError(t, err)
	ingress, err := NewCanonicalIngress(t.Context(), f.startup.db, allocator, f.auth)
	require.NoError(t, err)
	require.NoError(t, ingress.bindBusiness(t.Context(), f.cfg.Business))
	f.startup.ingress = ingress.Handler()

	// Original fixture is a paid one-day period at103 minor/seat/day. The
	// published monthly rate cannot retroactively alter its purchased terms.
	offer := seedCanonicalMonthly(t, f, f.now)
	var raw []byte
	require.NoError(t, f.f.DB.QueryRow(`SELECT snapshot FROM orders WHERE id=$1`, f.f.Order).Scan(&raw))
	var snap orderdraft.Snapshot
	require.NoError(t, json.Unmarshal(raw, &snap))
	_, err = f.f.DB.Exec(`INSERT INTO inbound_policy_checks VALUES($1,'owned-lab','clear','synthetic_only','synthetic_only',$2,$3,1)`, snap.Terms.PolicyHash, f.now, f.now.Add(time.Hour))
	require.NoError(t, err)
	var epoch string
	require.NoError(t, f.f.DB.QueryRow(`SELECT restore_epoch FROM security_recovery_state`).Scan(&epoch))
	p := auth.RestoreSessionPolicy{Epoch: epoch, CompletedAt: f.now.Add(-time.Minute), ClockSkewKnown: true}
	token, err := p.IssueUser(f.auth.Config.JWTUserSecret, uuid.MustParse(f.f.Owner), "", f.now, 24*time.Hour)
	require.NoError(t, err)
	cookie := &http.Cookie{Name: "user_token", Value: token}
	acceptPurchaseLegal(t, f, offer, f.now, recorderCanonicalRequest(f), cookie)
	body, _ := json.Marshal(orderdto.Request{SchemaVersion: 1, OwnerRef: f.f.Owner, Kind: "device_extension", ProductRef: f.f.Period, Quantity: 1, Currency: "RUB", Revision: 1})
	w := f.request("POST", "/api/user/orders/quote", string(body), cookie)
	require.Equal(t, 201, w.Code, w.Body.String())
	var quote orderdto.ReadView
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &quote))
	require.EqualValues(t, 52, quote.AmountMinor)
	require.True(t, quote.Purchased.QuotedEnd.Equal(f.NowEnd()))
	var count int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM device_extensions`).Scan(&count))
	require.Zero(t, count, "quote grants no right")
	// At exactly the end, no cheap stale quote can be created for a new period.
	f.now = f.NowEnd()
	require.Equal(t, 404, f.request("POST", "/api/user/orders/quote", string(body), cookie).Code)
}
func (f *canonicalAuthFixture) NowEnd() time.Time { return f.f.Now.Add(24 * time.Hour) }

func TestCanonicalBusinessSQLStartsWithoutRecoveryAndKeepsCheckoutClosed(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	policy := businessFixturePolicy()
	policy.Checkout = localCheckoutFixture("http://127.0.0.1:1")
	f.cfg.Business = policy
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, started.close()) })
	f.startup = started
	cookie, _ := f.mini(t, 97901)
	var owner string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=97901`).Scan(&owner))
	require.Equal(t, 200, f.request("GET", "/livez", "", cookie).Code)
	require.Equal(t, 200, f.request("GET", "/api/user/orders", "", cookie).Code)
	offer := seedCanonicalMonthly(t, f, f.now)
	acceptPurchaseLegal(t, f, offer, f.now, recorderCanonicalRequest(f), cookie)
	selection, _ := json.Marshal(orderdto.Request{SchemaVersion: 1, OwnerRef: owner, Kind: "ordinary_period", ProductRef: offer, Quantity: 3, Currency: "RUB", Revision: 1})
	response := f.request("POST", "/api/user/orders/quote", string(selection), cookie)
	require.Equal(t, 201, response.Code, response.Body.String())
	var quote orderdto.ReadView
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &quote))
	req := httptest.NewRequest("POST", "/api/user/orders/"+quote.ID+"/pay", nil)
	req.Host = "my.example.test"
	req.Header.Set("If-Match", quote.Purchased.SnapshotHash)
	req.AddCookie(cookie)
	response = httptest.NewRecorder()
	f.startup.handler().ServeHTTP(response, req)
	require.Equal(t, http.StatusConflict, response.Code, response.Body.String())
	var attempts int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM payment_attempts WHERE order_id=$1`, quote.ID).Scan(&attempts))
	require.Zero(t, attempts)
}

func TestCanonicalBusinessSQLMainStartsWithoutRecovery(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	policy := businessFixturePolicy()
	policy.Checkout = localCheckoutFixture("http://127.0.0.1:1")
	raw, err := json.Marshal(policy)
	require.NoError(t, err)
	request := startCanonicalProcess(t, f, []string{"R1_BUSINESS_POLICY=" + string(raw), "R1_PLATEGA_SIMULATOR_SECRET=" + policy.Checkout.Secret})
	status, body, _ := request("GET", "/livez", "", nil)
	require.Equal(t, 200, status, string(body))
	status, _, _ = request("GET", "/readyz", "", nil)
	require.Equal(t, 503, status)
}

func TestLaunchBusinessOwnerCapsPreserveUnknownAndStricterLimits(t *testing.T) {
	original := businessFixturePolicy().Limits
	capped := launchLimits(original)
	require.EqualValues(t, 10, capped.DeviceMaximum)
	require.EqualValues(t, 20, original.DeviceMaximum, "configuration is not mutated")
	original.PSPMaximumMinor = 100000001
	require.EqualValues(t, 100000000, launchLimits(original).PSPMaximumMinor)
	original.DeviceMaximum = 4
	require.EqualValues(t, 4, launchLimits(original).DeviceMaximum)
	require.Equal(t, orderdraft.Limits{}, launchLimits(orderdraft.Limits{}))
}

func TestCanonicalBusinessSQLLaunchTenDevicesIncludingBase(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	f.cfg.Business = businessFixturePolicy() // native fixture capability20; owner policy10
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	defer started.close()
	f.startup = started
	offer := seedCanonicalMonthly(t, f, f.now)
	cookie, _ := f.mini(t, 56991)
	var owner string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=56991`).Scan(&owner))
	acceptPurchaseLegal(t, f, offer, f.now, recorderCanonicalRequest(f), cookie)
	options := f.request("GET", "/api/user/order-options", "", cookie)
	require.Equal(t, 200, options.Code)
	require.Contains(t, options.Body.String(), `"maximum_devices":10`)
	for _, tc := range []struct {
		devices int64
		code    int
		amount  int64
	}{{3, 201, 19900}, {10, 201, 54900}, {11, 400, 0}, {2, 400, 0}} {
		body, _ := json.Marshal(orderdto.Request{SchemaVersion: 1, OwnerRef: owner, Kind: "ordinary_period", ProductRef: offer, Quantity: tc.devices, Currency: "RUB", Revision: 1})
		w := f.request("POST", "/api/user/orders/quote", string(body), cookie)
		require.Equal(t, tc.code, w.Code, w.Body.String())
		if tc.code == 201 {
			var quote orderdto.ReadView
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &quote))
			require.Equal(t, tc.amount, quote.AmountMinor)
		}
	}
}

func TestCanonicalBusinessSQLLiveBindsCheckoutAndRecovery(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	c := f.auth
	c.SnapshotRestore = true
	copyConfig := *c.Config
	copyConfig.PlategaMID = payment.LocalSimulatorMerchant
	copyConfig.PlategaSecret = strings.Repeat("s", 40)
	c.Config = &copyConfig
	allocator, err := v1candidate.NewPeriodAllocator(t.Context(), f.startup.db, c.Now, nil, nil)
	require.NoError(t, err)
	ingress, err := NewCanonicalIngress(t.Context(), f.startup.db, allocator, c)
	require.NoError(t, err)
	policy := businessFixturePolicy()
	policy.Checkout = localCheckoutFixture("https://api.payplatform.cc")
	policy.Checkout.Live = true
	policy.Checkout.ExportRecovery = true
	policy.Checkout.Workers = financeFixturePolicy()
	policy.Checkout.Capabilities.Scope = "live_t004_t072"
	policy.Checkout.Capabilities.MinimumMinor.Value = 100
	policy.Checkout.Capabilities.ManualReviewMissingID = true
	require.NoError(t, ingress.bindBusiness(t.Context(), policy))
	require.NotNil(t, ingress.receipts)
	require.NotNil(t, ingress.finance)
}
