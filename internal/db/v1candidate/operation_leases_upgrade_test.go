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

func TestUpgradeOperationLeasesAddsRuntimeLockTableWithoutChangingData(t *testing.T) {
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
	var usersBefore int
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&usersBefore))
	_, err := f.DB.ExecContext(ctx, `DROP TABLE operation_leases`)
	require.NoError(t, err)
	oldCatalog, err := catalogHash(ctx, f.DB)
	require.NoError(t, err)
	_, err = f.DB.ExecContext(ctx, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2 WHERE singleton`, preOperationLeasesFingerprint(), oldCatalog)
	require.NoError(t, err)

	role := "operation_lease_upgrade_" + fmt.Sprintf("%x", 23)
	_, err = f.DB.ExecContext(ctx, `CREATE ROLE `+role+` NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, dropErr := f.DB.ExecContext(context.Background(), `DROP OWNED BY `+role+`; DROP ROLE `+role)
		require.NoError(t, dropErr)
	})
	require.NoError(t, UpgradeOperationLeases(ctx, f.DB, role))
	for _, privilege := range []string{"SELECT", "INSERT", "UPDATE", "DELETE"} {
		var allowed bool
		require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT has_table_privilege($1,'operation_leases',$2)`, role, privilege).Scan(&allowed))
		require.Truef(t, allowed, "runtime role must have %s on operation_leases", privilege)
	}
	require.NoError(t, Verify(ctx, f.DB, Fingerprint()))
	var usersAfter int
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&usersAfter))
	require.Equal(t, usersBefore, usersAfter)
	var paused int
	require.NoError(t, f.DB.QueryRowContext(ctx, `SELECT count(*) FROM sales_policy WHERE mode='paused'`).Scan(&paused))
	require.Equal(t, 4, paused)
}
