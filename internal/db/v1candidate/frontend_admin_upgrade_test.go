package v1candidate

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/testutil"
)

func TestUpgradeFrontendAdminAdditivePreservesCanonicalData(t *testing.T) {
	f := testutil.R1PaidDevices(t, func(ctx context.Context, db *sql.DB) error {
		if err := InstallFresh(ctx, db); err != nil {
			return err
		}
		sales, err := NewSalesStore(db, time.Now, nil)
		if err != nil {
			return err
		}
		if _, err = sales.BeginRestore(ctx); err != nil {
			return err
		}
		_, err = db.ExecContext(ctx, `UPDATE sales_policy SET mode='paused',revision=revision+1,reason='fixture_restore_complete' WHERE mode='recovery_hold';
		 UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=clock_timestamp() WHERE singleton`)
		return err
	})
	ctx := context.Background()
	var beforeUsers, beforePeriods, beforePayments int
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&beforeUsers))
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT count(*) FROM access_periods`).Scan(&beforePeriods))
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT count(*) FROM financial_events`).Scan(&beforePayments))
	_, err := f.DB.ExecContext(ctx, `UPDATE settings SET value='preserve-me' WHERE key='storage_backend'`)
	require.NoError(t, err)

	// Reconstruct the exact pre-frontend-admin canonical catalog in this owned
	// disposable DB so the upgrade path, rather than only fresh install, runs.
	for _, statement := range []string{
		`DROP TABLE support_internal_notes`,
		`DROP TABLE bypass_package_editor_fields`,
		`DROP TABLE bypass_admin_config`,
		`DROP TABLE tariff_editor_fields`,
		`DROP TABLE owner_config_revisions`,
		`DROP TABLE mailing_deliveries`,
		`DROP TABLE mailings`,
		`DROP FUNCTION advance_mailing_revision()`,
		`DROP TABLE notification_scenarios`,
		`DROP FUNCTION advance_notification_owner_revision()`,
		`DROP TABLE notification_outbox`,
		`DROP VIEW notification_preferences`,
		`ALTER TABLE settings DROP CONSTRAINT settings_key_check`,
		`ALTER TABLE settings ADD CONSTRAINT settings_key_check CHECK(key IN ('storage_backend','guide_articles'))`,
		`DROP TABLE benefit_rule_daily_budget`,
		`DROP TABLE benefit_rule_account_budget`,
		`DROP FUNCTION monotone_benefit_rule_budget()`,
		`DROP FUNCTION monotone_benefit_rule_account_budget()`,
		`DROP SEQUENCE benefit_rule_id_seq`,
		`ALTER TABLE benefit_preferences DROP CONSTRAINT benefit_marketing_consent_consistent`,
		`ALTER TABLE benefit_preferences DROP COLUMN marketing_consent_at`,
		`ALTER TABLE benefit_rules DROP CONSTRAINT benefit_rule_name`,
		`ALTER TABLE benefit_rules DROP COLUMN name, DROP COLUMN daily_limit_days, DROP COLUMN account_limit_days`,
		`ALTER TABLE promo_definitions DROP COLUMN revision, DROP COLUMN disabled_at`,
		`ALTER TABLE benefit_preferences DROP COLUMN reminders, DROP COLUMN traffic, DROP COLUMN support, DROP COLUMN timezone, DROP COLUMN quiet_hours, DROP COLUMN quiet_start, DROP COLUMN quiet_end`,
		`DROP INDEX canonical_user_serial_id`,
		`ALTER TABLE users DROP COLUMN serial_id`,
		`ALTER TABLE users DROP COLUMN email`,
		`ALTER TABLE users DROP COLUMN tg_username`,
		`ALTER TABLE users DROP COLUMN is_active`,
		`ALTER TABLE users DROP COLUMN onboarding_completed`,
	} {
		_, err = f.DB.ExecContext(ctx, statement)
		require.NoError(t, err, statement)
	}
	oldCatalog, err := catalogHash(ctx, f.DB)
	require.NoError(t, err)
	_, err = f.DB.ExecContext(ctx, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2 WHERE singleton`, preBenefitLimitsFingerprint(), oldCatalog)
	require.NoError(t, err)
	var preHeld, owner, prePaused bool
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT s.recovery_hold,
	 has_schema_privilege(current_user,'public','CREATE') AND pg_has_role(current_user,c.relowner,'USAGE'),
	 (SELECT count(*)=4 AND bool_and(mode='paused') FROM sales_policy)
	 FROM security_recovery_state s CROSS JOIN pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
	 WHERE s.singleton AND n.nspname='public' AND c.relname='schema_fingerprint'`).Scan(&preHeld, &owner, &prePaused))
	require.False(t, preHeld, "upgrade is only admitted after restore hold is released")
	require.True(t, owner, "upgrade requires owned primary DDL authority")
	require.True(t, prePaused, "upgrade requires all four sales scopes paused")

	role := "frontend_upgrade_" + fmt.Sprintf("%x", 17)
	_, err = f.DB.ExecContext(ctx, `CREATE ROLE `+role+` NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, dropErr := f.DB.ExecContext(context.Background(), `DROP OWNED BY `+role+`; DROP ROLE `+role)
		require.NoError(t, dropErr)
	})
	require.NoError(t, UpgradeFrontendAdmin(ctx, f.DB, role))
	for _, table := range []string{"benefit_rule_daily_budget", "benefit_rule_account_budget"} {
		for _, privilege := range []string{"SELECT", "INSERT", "UPDATE"} {
			var allowed bool
			require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT has_table_privilege($1,$2,$3)`, role, table, privilege).Scan(&allowed))
			require.Truef(t, allowed, "%s must have %s on %s", role, privilege, table)
		}
	}
	var sequenceUsage bool
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT has_sequence_privilege($1,'benefit_rule_id_seq','USAGE')`, role).Scan(&sequenceUsage))
	require.True(t, sequenceUsage, "runtime rule management must allocate existing benefit rule IDs")
	require.NoError(t, Verify(ctx, f.DB, Fingerprint()))
	var afterUsers, afterPeriods, afterPayments int
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&afterUsers))
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT count(*) FROM access_periods`).Scan(&afterPeriods))
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT count(*) FROM financial_events`).Scan(&afterPayments))
	require.Equal(t, beforeUsers, afterUsers)
	require.Equal(t, beforePeriods, afterPeriods)
	require.Equal(t, beforePayments, afterPayments)
	var setting string
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key='storage_backend'`).Scan(&setting))
	require.Equal(t, "preserve-me", setting)
	var held bool
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&held))
	require.False(t, held)
	var paused int
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT count(*) FROM sales_policy WHERE mode='paused'`).Scan(&paused))
	require.Equal(t, 4, paused)
}
