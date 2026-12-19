package r1profile

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/entitlement"
)

func TestCanonicalPromoNonpaidPermitIsExactAndSingleUse(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	owner := uuid.NewString()
	policy, err := catalog.NewPolicy(catalog.ServerPolicy{ID: uuid.NewString(), Revision: 1, IncludedDevices: 3, SquadUUIDs: []string{uuid.NewString()}})
	require.NoError(t, err)
	source := entitlement.Source{Kind: "promo_days", Ref: uuid.NewString(), Actor: owner, Reason: "promo_redemption"}
	authority := canonicalPromoNonpaid{now: func() time.Time { return now }}
	p := actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: owner}
	ctx := actor.WithContext(t.Context(), p)
	require.ErrorIs(t, authority.AuthorizeNonpaid(ctx, owner, 1, source, policy.Snapshot(), 1), actor.ErrForbidden)
	proof := canonicalPromoSession{owner: owner, fingerprint: "fixture-digest", epoch: uuid.NewString(), issued: now.Add(-time.Minute), expires: now.Add(time.Hour), grant: &canonicalPromoGrantPermit{ref: source.Ref, policy: policy.Hash(), revision: 1, days: 1}}
	ctx = context.WithValue(ctx, canonicalPromoSessionKey{}, proof)
	for _, kind := range []string{"trial", "automation", "operator", "bypass"} {
		bad := source
		bad.Kind = kind
		require.ErrorIs(t, authority.AuthorizeNonpaid(ctx, owner, 1, bad, policy.Snapshot(), 1), actor.ErrForbidden)
	}
	require.ErrorIs(t, authority.AuthorizeNonpaid(ctx, owner, 2, source, policy.Snapshot(), 1), actor.ErrForbidden)
	require.ErrorIs(t, authority.AuthorizeNonpaid(ctx, owner, 1, source, policy.Snapshot(), 2), actor.ErrForbidden)
	bad := source
	bad.OrderID = uuid.NewString()
	require.ErrorIs(t, authority.AuthorizeNonpaid(ctx, owner, 1, bad, policy.Snapshot(), 1), actor.ErrForbidden)
	var wg sync.WaitGroup
	var successes atomic.Int32
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if authority.AuthorizeNonpaid(ctx, owner, 1, source, policy.Snapshot(), 1) == nil {
				successes.Add(1)
			}
		}()
	}
	wg.Wait()
	require.EqualValues(t, 1, successes.Load())
}
func TestCanonicalPromoDaysSQLServingStockReplayAndNoPaidSource(t *testing.T) {
	// Production allocation/transition time remains PostgreSQL time. The HTTP
	// fixture must agree with it, not override production with an auth test clock.
	f, cookie, owner, offer := promoServingFixture(t, time.Now().UTC().Truncate(time.Microsecond))
	acceptPurchaseLegal(t, f, offer, f.now, recorderCanonicalRequest(f), cookie)
	reader, err := v1candidate.NewCatalogReader(t.Context(), f.f.DB)
	require.NoError(t, err)
	terms, err := reader.Select(t.Context(), offer)
	require.NoError(t, err)
	raw, _ := json.Marshal(map[string]any{"day_policy": terms.Snapshot().Policy})
	_, err = f.f.DB.Exec(`INSERT INTO promo_definitions(code,kind,reward,max_uses,only_new,terms) VALUES('DAY1','days',1,1,false,$1),('DAYOVER','days',9223372036854775807,1,false,$1)`, string(raw))
	require.NoError(t, err)
	for i := 0; i < 2; i++ {
		w := f.request("POST", "/api/user/promo", `{"code":"DAY1"}`, cookie)
		require.Equal(t, 200, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), `"type":"days"`)
	}
	var count, paid, uses int
	var kind string
	var sourceOrder *string
	var start, end time.Time
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM access_periods WHERE user_id=$1`, owner).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, f.f.DB.QueryRow(`SELECT source_kind,source_order,starts_at,ends_at FROM access_periods WHERE user_id=$1`, owner).Scan(&kind, &sourceOrder, &start, &end))
	require.Equal(t, "promo_days", kind)
	require.Nil(t, sourceOrder)
	require.Equal(t, 24*time.Hour, end.Sub(start))
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM financial_events WHERE user_id=$1`, owner).Scan(&paid))
	require.Zero(t, paid)
	require.NoError(t, f.f.DB.QueryRow(`SELECT current_uses FROM promo_definitions WHERE code='DAY1'`).Scan(&uses))
	require.Equal(t, 1, uses)
	require.Equal(t, 400, f.request("POST", "/api/user/promo", `{"code":"DAYOVER"}`, cookie).Code)
	require.NoError(t, f.f.DB.QueryRow(`SELECT current_uses FROM promo_definitions WHERE code='DAYOVER'`).Scan(&uses))
	require.Zero(t, uses)
	other, _ := f.mini(t, 67892)
	acceptPurchaseLegal(t, f, offer, f.now, recorderCanonicalRequest(f), other)
	require.Equal(t, 400, f.request("POST", "/api/user/promo", `{"code":"DAY1"}`, other).Code)
	var otherOwner string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=67892`).Scan(&otherOwner))
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM access_periods WHERE user_id=$1`, otherOwner).Scan(&count))
	require.Zero(t, count)
	var periodState string
	require.NoError(t, f.f.DB.QueryRow(`SELECT state FROM access_periods WHERE user_id=$1`, owner).Scan(&periodState))
	require.Equal(t, "pending_activation", periodState, "no native activation authority is introduced")
}
