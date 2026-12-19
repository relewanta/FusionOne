package v1candidate

import (
	"testing"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/orderdraft"
)

func TestCatalogInitializationOwnerDraftReplayAndRollback(t *testing.T) {
	db, p, _, owner, _ := publicationFixture(t)
	exec(t, db, `DELETE FROM tariffs`)
	exec(t, db, `DELETE FROM product_policy`)
	policy := catalog.ServerPolicy{ID: id(30000), Revision: 1, IncludedDevices: 3, SquadUUIDs: []string{id(30001)}}
	offer := catalog.ServerOffer{ID: id(30002), PolicyID: policy.ID, Revision: 1, DurationDays: 30, BaseMinor: 19900, SeatRateMinor: 5000, RateBasisSeconds: 2592000, PSPMinimumMinor: 100, IncludedDevices: 3, Currency: "RUB", SaleState: "draft", Rounding: "half_up"}
	c := CatalogInitialization{ID: id(30003), Reason: "owner_approved_initial_catalog", Policy: policy, Offer: offer, Bypass: []orderdraft.BypassPackage{{ID: id(30004), Revision: 1, Bytes: 10000000000, PriceMinor: 1000, Currency: "RUB", Rounding: "half_up", PSPMinimumMinor: 100, SquadUUIDs: []string{id(30005)}}}}
	moderator := actor.WithContext(owner, actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "moderator", Role: "moderator"})
	require.Error(t, p.Initialize(moderator, c))
	bad := c
	bad.Offer.SaleState = "available"
	require.Error(t, p.Initialize(owner, bad))
	exec(t, db, `CREATE FUNCTION fail_catalog_init() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='catalog_initialized' THEN RAISE EXCEPTION 'fixture'; END IF; RETURN NEW; END $$`)
	exec(t, db, `CREATE TRIGGER fail_catalog_init BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION fail_catalog_init()`)
	require.Error(t, p.Initialize(owner, c))
	var n int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM product_policy`).Scan(&n))
	require.Zero(t, n)
	exec(t, db, `DROP TRIGGER fail_catalog_init ON admin_audit`)
	exec(t, db, `DROP FUNCTION fail_catalog_init()`)
	require.NoError(t, p.Initialize(owner, c))
	require.NoError(t, p.Initialize(owner, c))
	changed := c
	changed.Offer.BaseMinor++
	require.ErrorIs(t, p.Initialize(owner, changed), ErrResolutionConflict)
	var state string
	require.NoError(t, db.QueryRow(`SELECT sale_state FROM tariffs WHERE id=$1`, offer.ID).Scan(&state))
	require.Equal(t, "draft", state)
	require.NoError(t, db.QueryRow(`SELECT sale_state FROM bypass_packages WHERE id=$1`, id(30004)).Scan(&state))
	require.Equal(t, "draft", state)
	reader, err := NewCatalogReader(t.Context(), db)
	require.NoError(t, err)
	available, err := reader.Available(t.Context())
	require.NoError(t, err)
	require.Empty(t, available)
}
