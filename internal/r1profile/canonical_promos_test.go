package r1profile

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/repository"
)

func promoServingFixture(t *testing.T, clock ...time.Time) (*canonicalAuthFixture, *http.Cookie, string, string) {
	t.Helper()
	f := newCanonicalAuthFixture(t)
	if len(clock) > 0 {
		f.now = clock[0]
		f.auth.Now = func() time.Time { return f.now }
		f.cfg.Auth = &f.auth
		_, err := f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=$1`, f.now.Add(-time.Minute))
		require.NoError(t, err)
	}
	f.cfg.Business = businessFixturePolicy()
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, started.close()) })
	f.startup = started
	offer := seedCanonicalMonthly(t, f, f.now)
	cookie, _ := f.mini(t, 67891)
	var owner string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=67891`).Scan(&owner))
	_, err = f.f.DB.Exec(`INSERT INTO promo_definitions(code,kind,reward,max_uses,only_new,terms) VALUES('DEMO20','discount',20,2,false,$1)`, `{"tariff_ids":["`+offer+`"]}`)
	require.NoError(t, err)
	return f, cookie, owner, offer
}
func TestCanonicalPromoSQLRedemptionSelectionReplayAndRate(t *testing.T) {
	f, cookie, owner, offer := promoServingFixture(t)
	require.Equal(t, 401, f.request("POST", "/api/user/promo", `{"code":"DEMO20"}`).Code)
	cross := httptest.NewRequest("POST", "/api/user/promo", strings.NewReader(`{"code":"DEMO20"}`))
	cross.Host = "my.example.test"
	cross.Header.Set("Content-Type", "application/json")
	cross.Header.Set("Origin", "https://evil.example")
	cross.AddCookie(cookie)
	denied := httptest.NewRecorder()
	f.startup.handler().ServeHTTP(denied, cross)
	require.Equal(t, 403, denied.Code)

	require.Equal(t, 409, f.request("POST", "/api/user/promo", `{"code":"DEMO20"}`, cookie).Code)
	acceptPurchaseLegal(t, f, offer, f.now, recorderCanonicalRequest(f), cookie)
	require.Equal(t, 400, f.request("POST", "/api/user/promo", `{"code":"DEMO20","owner":"foreign"}`, cookie).Code)
	for i := 0; i < 2; i++ {
		w := f.request("POST", "/api/user/promo", `{"code":" demo20 "}`, cookie)
		require.Equal(t, 200, w.Code, w.Body.String())
		require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
		require.Contains(t, w.Body.String(), `"value":20`)
	}
	var options v1candidate.PurchaseOptions
	w := f.request("GET", "/api/user/order-options", "", cookie)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &options))
	require.Len(t, options.Discounts, 1)
	require.EqualValues(t, 20, options.Discounts[0].Percent)
	selection, _ := json.Marshal(orderdto.Request{SchemaVersion: 1, OwnerRef: owner, Kind: "ordinary_period", ProductRef: offer, Quantity: 3, Currency: "RUB", Revision: 1})
	r := httptest.NewRequest("POST", "/api/user/orders/quote", strings.NewReader(string(selection)))
	r.Host = "my.example.test"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Fusion-Discount-Grant", options.Discounts[0].Ref)
	r.AddCookie(cookie)
	quoted := httptest.NewRecorder()
	f.startup.handler().ServeHTTP(quoted, r)
	require.Equal(t, 201, quoted.Code, quoted.Body.String())
	var order orderdto.ReadView
	require.NoError(t, json.Unmarshal(quoted.Body.Bytes(), &order))
	require.EqualValues(t, 15920, order.AmountMinor)
	var uses, grants, paid int
	require.NoError(t, f.f.DB.QueryRow(`SELECT current_uses FROM promo_definitions WHERE code='DEMO20'`).Scan(&uses))
	require.Equal(t, 1, uses)
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM promo_grants WHERE user_id=$1`, owner).Scan(&grants))
	require.Equal(t, 1, grants)
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM financial_events WHERE user_id=$1`, owner).Scan(&paid))
	require.Zero(t, paid)
	// Same request is idempotent, but still bounded against brute force.
	require.Equal(t, 200, f.request("POST", "/api/user/promo", `{"code":"DEMO20"}`, cookie).Code)
	require.Equal(t, 429, f.request("POST", "/api/user/promo", `{"code":"DEMO20"}`, cookie).Code)
}
func TestCanonicalPromoSQLAuthorityRequiresPrivateCurrentSessionAndSourcePermit(t *testing.T) {
	f, cookie, owner, offer := promoServingFixture(t)
	acceptPurchaseLegal(t, f, offer, f.now, recorderCanonicalRequest(f), cookie)
	var epoch string
	require.NoError(t, f.f.DB.QueryRow(`SELECT restore_epoch FROM security_recovery_state`).Scan(&epoch))
	p := actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: owner}
	authority := canonicalPromoAuthority{now: func() time.Time { return f.now }}
	require.ErrorIs(t, authority.AuthorizePromo(actor.WithContext(t.Context(), p), nil, p, owner, 1, "DEMO20"), actor.ErrForbidden)
	ctx := context.WithValue(actor.WithContext(t.Context(), p), canonicalPromoSessionKey{}, canonicalPromoSession{owner: owner, fingerprint: repository.SessionTokenDigest(cookie.Value), epoch: epoch, issued: f.now, expires: f.now.Add(time.Hour)})
	tx, err := f.f.DB.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer tx.Rollback()
	require.NoError(t, authority.AuthorizePromo(ctx, tx, p, owner, 1, "DEMO20"))
	require.NoError(t, repository.New(f.f.DB).RevokeSession(t.Context(), cookie.Value, f.now.Add(time.Hour)))
	require.ErrorIs(t, authority.AuthorizePromo(ctx, tx, p, owner, 1, "DEMO20"), actor.ErrForbidden)
	require.NoError(t, tx.Rollback())
	require.Equal(t, 401, f.request("POST", "/api/user/promo", `{"code":"DEMO20"}`, cookie).Code)
	// This auth-only fixture uses a future authentication clock; it cannot
	// turn that session into a source capability at PostgreSQL/server time.
	other, _ := f.mini(t, 67892)
	var otherOwner string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=67892`).Scan(&otherOwner))
	acceptPurchaseLegal(t, f, offer, f.now, recorderCanonicalRequest(f), other)
	reader, err := v1candidate.NewCatalogReader(t.Context(), f.f.DB)
	require.NoError(t, err)
	terms, err := reader.Select(t.Context(), offer)
	require.NoError(t, err)
	raw, _ := json.Marshal(map[string]any{"day_policy": terms.Snapshot().Policy})
	_, err = f.f.DB.Exec(`INSERT INTO promo_definitions(code,kind,reward,max_uses,only_new,terms) VALUES('DAY1','days',1,1,false,$1)`, string(raw))
	require.NoError(t, err)
	require.Equal(t, 400, f.request("POST", "/api/user/promo", `{"code":"DAY1"}`, other).Code)
	var uses, periods int
	require.NoError(t, f.f.DB.QueryRow(`SELECT current_uses FROM promo_definitions WHERE code='DAY1'`).Scan(&uses))
	require.Zero(t, uses)
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM access_periods WHERE user_id=$1`, otherOwner).Scan(&periods))
	require.Zero(t, periods)
}
