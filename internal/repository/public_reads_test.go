package repository

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/testutil"
)

type publicReadDB struct {
	*sql.DB
	queries             int
	lastQuery, lastKeys string
}

func (d *publicReadDB) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	d.queries++
	d.lastQuery = q
	if len(args) > 0 {
		if v, ok := args[0].(driver.Valuer); ok {
			raw, err := v.Value()
			if err == nil {
				d.lastKeys = fmt.Sprint(raw)
			}
		}
	}
	return d.DB.QueryContext(ctx, q, args...)
}
func TestPublicReadSQLBatchedCatalogAndSettingsAllowlist(t *testing.T) {
	db := testutil.Postgres(t)
	ctx := context.Background()
	counted := &publicReadDB{DB: db}
	repo := newRepository(db, counted)
	_, err := db.Exec(`INSERT INTO settings(key,value) VALUES('app_logo',repeat('fixture_private_logo',5000)),('private_token','fixture_private_token'),('app_name','Public Test') ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`)
	require.NoError(t, err)
	settings, err := repo.LoadPublicSettings(ctx, &config.Config{})
	require.NoError(t, err)
	require.Equal(t, "Public Test", settings.AppName)
	require.Equal(t, 1, counted.queries)
	require.Contains(t, counted.lastQuery, "WHERE key = ANY")
	require.NotContains(t, counted.lastKeys, "app_logo")
	require.NotContains(t, counted.lastKeys, "private_token")
	for _, n := range []int{1, 150} {
		_, err = db.Exec(`DELETE FROM tariff_squads;DELETE FROM tariffs`)
		require.NoError(t, err)
		_, err = db.Exec(`INSERT INTO tariffs(name,price,duration_days,included_devices,extra_device_price,is_active,sort_order) SELECT 'fixture-'||i,100,30,3,10,true,i FROM generate_series(1,$1::integer) AS i`, n)
		require.NoError(t, err)
		squad := uuid.MustParse("09000000-0000-4000-8000-000000000001")
		_, err = db.Exec(`INSERT INTO tariff_squads(tariff_id,squad_id) SELECT id,$1::uuid FROM tariffs`, squad)
		require.NoError(t, err)
		counted.queries = 0
		tariffs, err := repo.Tariff.ListActive(ctx)
		require.NoError(t, err)
		require.Len(t, tariffs, n)
		require.Equal(t, 2, counted.queries, "catalog query count independent of tariff count")
		for _, tariff := range tariffs {
			require.Equal(t, []string{squad.String()}, tariff.SquadUUIDs)
		}
	}
}
