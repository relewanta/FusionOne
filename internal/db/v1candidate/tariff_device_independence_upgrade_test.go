package v1candidate

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestTariffDeviceIndependenceUpgradePreservesCatalogAndEnablesPerOfferValue(t *testing.T) {
	if os.Getenv("INTEGRATION_DATABASE_URL") == "" {
		t.Skip("owned SQL fixture required")
	}
	require.Equal(t, catalogDSN, os.Getenv("INTEGRATION_DATABASE_URL"))
	admin, err := sql.Open("postgres", catalogDSN)
	require.NoError(t, err)
	name := "tariff_devices_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.Exec(`CREATE DATABASE ` + name)
	require.NoError(t, err)
	u, err := url.Parse(catalogDSN)
	require.NoError(t, err)
	u.Path = "/" + name
	db, err := sql.Open("postgres", u.String())
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, db.Close())
		_, e := admin.Exec(`DROP DATABASE ` + name)
		require.NoError(t, e)
		require.NoError(t, admin.Close())
	})
	ctx := context.Background()
	require.NoError(t, InstallFresh(ctx, db))
	policyID, offerA, offerB := id(40101), id(40102), id(40103)
	_, err = db.Exec(`INSERT INTO product_policy(id,singleton,revision,included_devices,ordinary_policy) VALUES($1,true,1,3,'{"squad_uuids":["40000000-0000-4000-8000-000000000001"]}')`, policyID)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO tariffs(id,policy_id,duration_days,base_price_minor,included_devices,extra_seat_rate,currency,sale_state,revision) VALUES
($1,$3,30,19900,3,'{"rate_minor":5000,"basis_seconds":2592000,"psp_minimum_minor":100,"rounding_policy":"half_up"}','RUB','available',1),
($2,$3,90,49900,3,'{"rate_minor":10000,"basis_seconds":7776000,"psp_minimum_minor":100,"rounding_policy":"half_up"}','RUB','available',1)`, offerA, offerB, policyID)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,revision) VALUES(true,$1,false,1)`, id(40104))
	require.NoError(t, err)
	runtimeRole := fmt.Sprintf("tariff_runtime_%x", 40105)
	_, err = db.Exec(`CREATE ROLE ` + runtimeRole + ` NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, e := db.Exec(`DROP OWNED BY ` + runtimeRole + `; DROP ROLE ` + runtimeRole)
		require.NoError(t, e)
	})
	// Recreate the exact preceding catalog constraints/fingerprint to exercise
	// the supported online upgrade path rather than only its fresh-install SQL.
	_, err = db.Exec(`ALTER TABLE tariffs DROP CONSTRAINT tariffs_included_devices_check;
ALTER TABLE tariffs ADD CONSTRAINT tariffs_included_devices_check CHECK(included_devices=3);
ALTER TABLE access_periods DROP CONSTRAINT access_periods_base_devices_check;
ALTER TABLE access_periods ADD CONSTRAINT access_periods_base_devices_check CHECK(base_devices=3)`)
	require.NoError(t, err)
	oldCatalog, err := catalogHash(ctx, db)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2 WHERE singleton`, preTariffDeviceIndependenceFingerprint(), oldCatalog)
	require.NoError(t, err)
	require.NoError(t, UpgradeTariffDeviceIndependence(ctx, db, runtimeRole))
	require.NoError(t, Verify(ctx, db, Fingerprint()))
	var aDevices, bDevices, policyDevices int
	require.NoError(t, db.QueryRow(`SELECT (SELECT included_devices FROM tariffs WHERE id=$1),(SELECT included_devices FROM tariffs WHERE id=$2),(SELECT included_devices FROM product_policy WHERE singleton)`, offerA, offerB).Scan(&aDevices, &bDevices, &policyDevices))
	require.Equal(t, 3, aDevices)
	require.Equal(t, 3, bDevices)
	require.Equal(t, 3, policyDevices)
	_, err = db.Exec(`UPDATE tariffs SET included_devices=5,revision=revision+1 WHERE id=$1`, offerA)
	require.NoError(t, err)
	require.NoError(t, db.QueryRow(`SELECT included_devices FROM tariffs WHERE id=$1`, offerB).Scan(&bDevices))
	require.Equal(t, 3, bDevices, "per-tariff edit must not change another offer")
	_, err = db.Exec(`UPDATE tariffs SET included_devices=2 WHERE id=$1`, offerA)
	require.Error(t, err, "Panel-supported lower bound remains enforced")
}
