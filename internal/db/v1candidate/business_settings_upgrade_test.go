package v1candidate

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/testutil"
)

func TestBusinessSettingsSQLUpgradePreservesPreviousR1(t *testing.T) {
	f := testutil.R1PaidDevices(t, InstallFresh)
	ctx := t.Context()
	admin, err := NewSalesStore(f.DB, time.Now, nil)
	require.NoError(t, err)
	_, err = admin.BeginRestore(ctx)
	require.NoError(t, err)

	old := frontendAdminSQL[strings.Index(frontendAdminSQL, "ALTER TABLE settings DROP"):strings.Index(frontendAdminSQL, "CREATE TABLE owner_config_revisions")]
	_, err = f.DB.Exec(old)
	require.NoError(t, err)
	_, err = f.DB.Exec(`DROP INDEX one_active_attempt_per_user`)
	require.NoError(t, err)
	oldCatalog, err := catalogHash(ctx, f.DB)
	require.NoError(t, err)
	_, err = f.DB.Exec(`UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2 WHERE singleton`, preBusinessSettingsFingerprint(), oldCatalog)
	require.NoError(t, err)
	require.NoError(t, Verify(ctx, f.DB, Fingerprint()), "the new runtime can read the prior R1 baseline")

	_, err = f.DB.Exec(`UPDATE sales_policy SET mode='open',revision=revision+1 WHERE scope='all'`)
	require.NoError(t, err)
	require.Error(t, UpgradeBusinessSettings(ctx, f.DB), "migration requires closed sales")
	_, err = f.DB.Exec(`UPDATE sales_policy SET mode='recovery_hold',revision=revision+1 WHERE scope='all'`)
	require.NoError(t, err)
	// Inject a DDL failure outside the public catalog to exercise rollback
	// after the migration has passed its fingerprint checks.
	_, err = f.DB.Exec(`CREATE SCHEMA stage4_fault;
 CREATE FUNCTION stage4_fault.reject_ddl() RETURNS event_trigger LANGUAGE plpgsql AS $$
 BEGIN RAISE EXCEPTION 'fixture migration failure'; END $$;
 CREATE EVENT TRIGGER stage4_reject_ddl ON ddl_command_start WHEN TAG IN ('ALTER TABLE')
 EXECUTE FUNCTION stage4_fault.reject_ddl();`)
	require.NoError(t, err)
	require.Error(t, UpgradeBusinessSettings(ctx, f.DB))
	_, err = f.DB.Exec(`DROP EVENT TRIGGER stage4_reject_ddl; DROP SCHEMA stage4_fault CASCADE;`)
	require.NoError(t, err)
	var unchanged string
	require.NoError(t, f.DB.QueryRow(`SELECT source_hash FROM schema_fingerprint WHERE singleton`).Scan(&unchanged))
	require.Equal(t, preBusinessSettingsFingerprint(), unchanged)
	for range 2 {
		require.NoError(t, UpgradeBusinessSettings(ctx, f.DB))
		require.NoError(t, Verify(ctx, f.DB, Fingerprint()))
	}
	var source, guides string
	var orders, heldScopes int
	require.NoError(t, f.DB.QueryRow(`SELECT source_hash,(SELECT value FROM settings WHERE key='guide_articles'),
 (SELECT count(*) FROM orders),(SELECT count(*) FROM sales_policy WHERE mode='recovery_hold') FROM schema_fingerprint WHERE singleton`).Scan(&source, &guides, &orders, &heldScopes))
	require.Equal(t, Fingerprint(), source)
	require.Equal(t, "[]", guides)
	require.Equal(t, 1, orders)
	require.Equal(t, 4, heldScopes)
	_, err = f.DB.Exec(`INSERT INTO settings (key,value) VALUES ('r1_quote_settings','{}'),('r1_business_settings','{}')`)
	require.NoError(t, err)
	_, err = f.DB.Exec(`INSERT INTO settings (key,value) VALUES ('unknown_setting','{}')`)
	require.Error(t, err, "the existing allowlist still rejects unrelated keys")
}
