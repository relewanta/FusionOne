package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/google/uuid"
	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"net/url"
	"os"
	"remnawave-fusion/internal/domain/catalog"
	"strings"
	"testing"
)

const catalogDSN = "postgres://p014:p014-local-only@postgres:5432/fusion_p014?sslmode=disable&connect_timeout=3"

func catalogDB(t *testing.T) (*sql.DB, *CatalogReader) {
	if os.Getenv("INTEGRATION_DATABASE_URL") == "" {
		t.Skip("INTEGRATION_DATABASE_URL not set; requires owned integration fixture")
	}
	t.Helper()
	require.Equal(t, catalogDSN, os.Getenv("INTEGRATION_DATABASE_URL"), "only isolated P014")
	admin, e := sql.Open("postgres", catalogDSN)
	require.NoError(t, e)
	name := "catalog_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, e = admin.Exec(`CREATE DATABASE ` + name)
	require.NoError(t, e)
	u, e := url.Parse(catalogDSN)
	require.NoError(t, e)
	u.Path = "/" + name
	db, e := sql.Open("postgres", u.String())
	require.NoError(t, e)
	retain := os.Getenv("T072_KEEP_TEST_DB") == "1"
	if retain {
		t.Logf("T072_TEST_DATABASE_RETAINED name=%s", name)
	}
	t.Cleanup(func() {
		require.NoError(t, db.Close())
		if !retain {
			_, e := admin.Exec(`DROP DATABASE ` + name)
			require.NoError(t, e)
		}
		require.NoError(t, admin.Close())
	})
	require.NoError(t, InstallFresh(context.Background(), db))
	reader, e := NewCatalogReader(context.Background(), db)
	require.NoError(t, e)
	_, e = db.Exec(`INSERT INTO product_policy VALUES($1,TRUE,1,3,'{"squad_uuids":["40000000-0000-4000-8000-000000000001"]}')`, id(1))
	require.NoError(t, e)
	_, e = db.Exec(`INSERT INTO tariffs VALUES($1,$2,1,101,3,'{"rate_minor":103,"basis_seconds":86400,"psp_minimum_minor":1,"rounding_policy":"half_up"}','RUB','available',1),($3,$2,2,202,3,'{"rate_minor":207,"basis_seconds":172800,"psp_minimum_minor":1,"rounding_policy":"floor"}','RUB','available',1)`, id(2), id(1), id(3))
	require.NoError(t, e)
	_, e = db.Exec(`INSERT INTO tariff_editor_fields(tariff_id,display_name,sort_order) VALUES($1,'Longer',20),($2,'Shorter',10)`, id(2), id(3))
	require.NoError(t, e)
	return db, reader
}
func TestCatalogSQLVisibilityAndSharedPolicy(t *testing.T) {
	db, r := catalogDB(t)
	ctx := context.Background()
	offers, e := r.Available(ctx)
	require.NoError(t, e)
	require.Len(t, offers, 2)
	require.Equal(t, id(3), offers[0].Snapshot().OfferID, "admin order takes precedence over duration")
	require.Equal(t, id(2), offers[1].Snapshot().OfferID)
	require.Equal(t, 3, offers[0].Snapshot().Policy.IncludedDevices)
	require.Equal(t, offers[0].Snapshot().PolicyHash, offers[1].Snapshot().PolicyHash)
	for _, state := range []string{"draft", "paused", "retired"} {
		_, e = db.Exec(`UPDATE tariffs SET sale_state=$2 WHERE id=$1`, id(2), state)
		require.NoError(t, e)
		_, e = r.Select(ctx, id(2))
		require.ErrorIs(t, e, catalog.ErrUnavailable)
		list, e := r.Available(ctx)
		require.NoError(t, e)
		require.Len(t, list, 1)
	}
	_, e = db.Exec(`UPDATE tariffs SET included_devices=4 WHERE id=$1`, id(3))
	require.NoError(t, e)
	changed, e := r.Select(ctx, id(3))
	require.NoError(t, e)
	require.Equal(t, 4, changed.IncludedDevices())
	_, e = db.Exec(`UPDATE tariffs SET sale_state='available' WHERE id=$1`, id(2))
	require.NoError(t, e)
	unchanged, e := r.Select(ctx, id(2))
	require.NoError(t, e)
	require.Equal(t, 3, unchanged.IncludedDevices(), "editing one tariff must not change another")
	_, e = db.Exec(`UPDATE product_policy SET included_devices=4`)
	require.Error(t, e)
	_, e = db.Exec(`UPDATE product_policy SET ordinary_policy='{"squad_uuids":[]}'`)
	require.NoError(t, e)
	_, e = r.Select(ctx, id(3))
	require.ErrorIs(t, e, catalog.ErrInvalid)
}
func TestCatalogSQLOwnedTermsSurviveHideAndRemoval(t *testing.T) {
	db, r := catalogDB(t)
	ctx := context.Background()
	terms, e := r.Select(ctx, id(2))
	require.NoError(t, e)
	raw, e := json.Marshal(terms.Snapshot())
	require.NoError(t, e)
	_, e = db.Exec(`INSERT INTO users(id,access_state,revision) VALUES($1,'enabled',1),($2,'enabled',1)`, userA, userB)
	require.NoError(t, e)
	_, e = db.Exec(`INSERT INTO orders(id,user_id,kind,schema_version,snapshot,snapshot_hash,amount_minor,currency,valid_until,account_revision,channel,status,created_at) VALUES($1,$2,'ordinary_period',1,$3,$4,101,'RUB','2028-03-01Z',1,'web','draft','2028-02-29Z')`, id(10), userA, string(raw), terms.Hash())
	require.NoError(t, e)
	_, e = db.Exec(`UPDATE tariffs SET sale_state='paused',base_price_minor=999 WHERE id=$1`, id(2))
	require.NoError(t, e)
	_, e = r.Select(ctx, id(2))
	require.ErrorIs(t, e, catalog.ErrUnavailable)
	_, e = db.Exec(`UPDATE product_policy SET revision=2,ordinary_policy='{"squad_uuids":["40000000-0000-4000-8000-000000000002"]}'`)
	require.NoError(t, e)
	_, e = db.Exec(`DELETE FROM tariffs WHERE id=$1`, id(2))
	require.NoError(t, e)
	old, e := r.TermsForOrder(ctx, id(10), userA)
	require.NoError(t, e)
	require.Equal(t, terms.Hash(), old.Hash())
	require.Equal(t, int64(101), old.Snapshot().BaseMinor)
	_, e = r.TermsForOrder(ctx, id(10), userB)
	require.ErrorIs(t, e, catalog.ErrUnavailable)
	_, e = db.Exec(`UPDATE orders SET snapshot=jsonb_set(snapshot,'{base_minor}','999') WHERE id=$1`, id(10))
	require.Error(t, e, "order terms are immutable")
	// Draft terms retrieval is NOT evidence that an order was paid/access granted.
	var status string
	require.NoError(t, db.QueryRow(`SELECT status FROM orders WHERE id=$1`, id(10)).Scan(&status))
	require.Equal(t, "draft", status)
}
func TestCatalogSQLPublicationSnapshotAndClosedRate(t *testing.T) {
	db, r := catalogDB(t)
	ctx := context.Background()
	old, e := r.Select(ctx, id(2))
	require.NoError(t, e)
	tx, e := db.BeginTx(ctx, nil)
	require.NoError(t, e)
	defer tx.Rollback()
	_, e = tx.Exec(`UPDATE product_policy SET revision=2,ordinary_policy='{"squad_uuids":["40000000-0000-4000-8000-000000000002"]}'`)
	require.NoError(t, e)
	_, e = tx.Exec(`UPDATE tariffs SET revision=2,base_price_minor=202 WHERE id=$1`, id(2))
	require.NoError(t, e)
	before, e := r.Select(ctx, id(2))
	require.NoError(t, e)
	require.Equal(t, old.Hash(), before.Hash())
	require.NoError(t, tx.Commit())
	after, e := r.Select(ctx, id(2))
	require.NoError(t, e)
	require.Equal(t, int64(202), after.Snapshot().BaseMinor)
	require.Equal(t, int64(2), after.Snapshot().Policy.Revision)
	require.NotEqual(t, old.Hash(), after.Hash())
	_, e = db.Exec(`UPDATE tariffs SET extra_seat_rate='{"rate_minor":1,"basis_seconds":86400,"psp_minimum_minor":1}' WHERE id=$1`, id(2))
	require.NoError(t, e)
	_, e = r.Select(ctx, id(2))
	require.EqualError(t, e, "policy_required")
	_, e = db.Exec(`UPDATE tariffs SET extra_seat_rate='{"rate_minor":1,"basis_seconds":86400,"psp_minimum_minor":1,"rounding_policy":"half_up","client_override":true}' WHERE id=$1`, id(2))
	require.NoError(t, e)
	_, e = r.Select(ctx, id(2))
	require.ErrorIs(t, e, catalog.ErrInvalid)
}
