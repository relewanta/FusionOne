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

func TestUpgradeOwnerMFARecoveryAddsOnlyGrantedCapabilityTable(t *testing.T) {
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
		_, err = db.ExecContext(ctx, `UPDATE sales_policy SET mode='paused',revision=revision+1,reason='fixture_restore_complete' WHERE mode='recovery_hold'; UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=clock_timestamp() WHERE singleton`)
		return err
	})
	ctx := context.Background()
	_, err := f.DB.ExecContext(ctx, `DROP TABLE owner_mfa_recovery`)
	require.NoError(t, err)
	_, err = f.DB.ExecContext(ctx, `UPDATE schema_fingerprint SET source_hash=$1 WHERE singleton`, preOwnerMFARecoveryFingerprint())
	require.NoError(t, err)
	old, err := catalogHash(ctx, f.DB)
	require.NoError(t, err)
	_, err = f.DB.ExecContext(ctx, `UPDATE schema_fingerprint SET catalog_hash=$1 WHERE singleton`, old)
	require.NoError(t, err)
	role := fmt.Sprintf("owner_mfa_recovery_%x", 19)
	_, err = f.DB.ExecContext(ctx, `CREATE ROLE `+role+` NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE`)
	require.NoError(t, err)
	backupRole := fmt.Sprintf("owner_mfa_backup_readonly_%x", 19)
	_, err = f.DB.ExecContext(ctx, `CREATE ROLE `+backupRole+` NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE`)
	require.NoError(t, err)
	_, err = f.DB.ExecContext(ctx, `GRANT SELECT ON admin_users TO `+backupRole)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, e := f.DB.ExecContext(context.Background(), `DROP OWNED BY `+role+`; DROP ROLE `+role)
		require.NoError(t, e)
		_, e = f.DB.ExecContext(context.Background(), `DROP OWNED BY `+backupRole+`; DROP ROLE `+backupRole)
		require.NoError(t, e)
	})
	var usersBefore int
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&usersBefore))
	require.NoError(t, UpgradeOwnerMFARecovery(ctx, f.DB, role))
	require.NoError(t, Verify(ctx, f.DB, Fingerprint()))
	for _, priv := range []string{"SELECT", "INSERT", "UPDATE", "DELETE"} {
		var allowed bool
		require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT has_table_privilege($1,'owner_mfa_recovery',$2)`, role, priv).Scan(&allowed))
		require.True(t, allowed)
	}
	for _, priv := range []string{"INSERT", "UPDATE", "DELETE"} {
		var allowed bool
		require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT has_table_privilege($1,'owner_mfa_recovery',$2)`, backupRole, priv).Scan(&allowed))
		require.False(t, allowed, "read-only backup reader must not inherit Owner recovery write access")
	}
	_, err = f.DB.ExecContext(ctx, `GRANT INSERT,UPDATE,DELETE ON owner_mfa_recovery TO `+backupRole)
	require.NoError(t, err)
	require.NoError(t, RestrictOwnerMFARecoveryReadOnlyRoles(ctx, f.DB))
	require.NoError(t, RestrictOwnerMFARecoveryReadOnlyRoles(ctx, f.DB), "the explicit repair is idempotent")
	for _, priv := range []string{"INSERT", "UPDATE", "DELETE"} {
		var allowed bool
		require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT has_table_privilege($1,'owner_mfa_recovery',$2)`, backupRole, priv).Scan(&allowed))
		require.False(t, allowed)
	}
	var after int
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&after))
	require.Equal(t, usersBefore, after)
	var hold bool
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&hold))
	require.False(t, hold)
	var paused int
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT count(*) FROM sales_policy WHERE mode='paused'`).Scan(&paused))
	require.Equal(t, 4, paused)
}
