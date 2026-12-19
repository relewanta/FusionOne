package v1candidate

import (
	"context"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/service"
	"testing"
)

func TestCanonicalConsumersSQLPromoServiceAtomicReplayNoLegacyWrite(t *testing.T) {
	db, _, _, store, c, _ := promoFixture(t)
	p := catalog.ServerPolicy{ID: id(1), Revision: 1, IncludedDevices: 3, SquadUUIDs: []string{"40000000-0000-4000-8000-000000000001"}}
	seedPromo(t, db, "PROFILE3", "days", 3, 1, promoTerms{DayPolicy: &p})
	// No legacy repository/config/VPN port: any fallback would fail this test.
	svc, err := service.NewUserService(nil, nil, nil).WithR1Promos(store)
	require.NoError(t, err)
	owner := uuid.MustParse(c.OwnerID)
	ctx := promoOwner(c.OwnerID)
	for range 2 {
		result, key, err := svc.ActivatePromo(ctx, owner, " profile3 ")
		require.NoError(t, err)
		require.Empty(t, key)
		require.Equal(t, service.PromoTypeDays, result.Type)
		require.Equal(t, 3, result.Value)
	}
	var sources, grants, uses, money int
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM access_periods WHERE source_kind='promo_days'),(SELECT count(*) FROM promo_grants),(SELECT current_uses FROM promo_definitions WHERE code='PROFILE3'),(SELECT count(*) FROM financial_events)`).Scan(&sources, &grants, &uses, &money))
	require.Equal(t, 1, sources)
	require.Equal(t, 1, grants)
	require.Equal(t, 1, uses)
	require.Zero(t, money)
	result, _, err := svc.ActivatePromo(ctx, owner, "DEMO20")
	require.NoError(t, err)
	require.Equal(t, service.PromoTypeDiscount, result.Type)
	require.Equal(t, 20, result.Value)
	// A failed authorization cannot trigger a legacy alternate redemption.
	_, _, err = svc.ActivatePromo(context.Background(), owner, "DEMO20")
	require.Error(t, err)
	_, err = service.NewUserService(nil, nil, nil).WithR1Promos(nil)
	require.Error(t, err)
}
func TestCanonicalConsumersSQLVPNProjectionCannotGrantOrConfirm(t *testing.T) {
	db, a, ownerSources, current, _, c, owner, _ := ownerSourcesFixture(t)
	gift, err := ownerSources.Grant(owner, c, current.Policy.Snapshot())
	require.NoError(t, err)
	exec(t, db, `INSERT INTO remote_identities(id,user_id,mode,epoch,remote_ref,state) VALUES($1,$2,'ordinary',1,'fixture/canonical/1','current')`, id(16001), c.OwnerID)
	vpn, err := service.NewR1VPNService(a)
	require.NoError(t, err)
	require.Nil(t, vpn.Client())
	for range 2 {
		require.NoError(t, vpn.SyncSubscription(context.Background(), uuid.MustParse(c.OwnerID)))
		require.NoError(t, vpn.SyncDeviceCount(context.Background(), uuid.MustParse(c.OwnerID)))
	}
	var sources, applied int
	var phase string
	var generation int64
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM access_periods`).Scan(&sources))
	require.Equal(t, 3, sources)
	require.NoError(t, db.QueryRow(`SELECT desired_generation,applied_generation,phase FROM vpn_projection WHERE identity_id=$1`, id(16001)).Scan(&generation, &applied, &phase))
	require.Positive(t, generation)
	require.Zero(t, applied)
	require.Equal(t, "idle", phase)
	var remains string
	require.NoError(t, db.QueryRow(`SELECT source_kind FROM access_periods WHERE id=$1`, gift.ID).Scan(&remains))
	require.Equal(t, "operator", remains)
	_, err = service.NewR1VPNService(nil)
	require.Error(t, err)
	require.ErrorIs(t, vpn.SyncSubscription(context.Background(), uuid.Nil), ErrAllocationResolution)
}
