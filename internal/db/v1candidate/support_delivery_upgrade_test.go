package v1candidate

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/testutil"
)

func TestSupportDeliveryUpgradePreservesRecoveryHoldAndRequiresPausedSales(t *testing.T) {
	f := testutil.R1PaidDevices(t, func(ctx context.Context, db *sql.DB) error {
		return InstallFresh(ctx, db)
	})
	db := f.DB
	ctx := context.Background()
	seedOpenSalesFixture(t, db)
	_, err := db.ExecContext(ctx, `DROP TABLE support_notification_outbox`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE sales_policy SET mode='paused',revision=revision+1,reason='fixture_recovery_complete'`)
	require.NoError(t, err)
	catalog, err := catalogHash(ctx, db)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2 WHERE singleton`, preSupportDeliveryFingerprint(), catalog)
	require.NoError(t, err)
	role := "support_delivery_" + uuid.NewString()[:8]
	_, err = db.ExecContext(ctx, `CREATE ROLE `+role+` NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE`)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = db.ExecContext(context.Background(), `DROP OWNED BY `+role+`; DROP ROLE `+role) })

	_, err = db.ExecContext(ctx, `UPDATE security_recovery_state SET recovery_hold=false WHERE singleton`)
	require.NoError(t, err)
	require.NoError(t, UpgradeSupportDelivery(ctx, db, role))
	require.NoError(t, Verify(ctx, db, Fingerprint()))
	var held bool
	require.NoError(t, db.QueryRowContext(ctx, `SELECT recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&held))
	require.False(t, held, "migration must preserve recovery state")
	_, err = db.ExecContext(ctx, `UPDATE security_recovery_state SET recovery_hold=true WHERE singleton`)
	require.NoError(t, err)
	require.NoError(t, UpgradeSupportDelivery(ctx, db, role), "the exact installed version is an idempotent no-op")
	require.NoError(t, db.QueryRowContext(ctx, `SELECT recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&held))
	require.True(t, held, "idempotent upgrade must preserve recovery state")
	for _, privilege := range []string{"SELECT", "INSERT", "UPDATE"} {
		var granted bool
		require.NoError(t, db.QueryRowContext(ctx, `SELECT has_table_privilege($1,'support_notification_outbox',$2)`, role, privilege).Scan(&granted))
		require.True(t, granted, fmt.Sprintf("runtime role must have %s", privilege))
	}
	_, err = db.ExecContext(ctx, `UPDATE sales_policy SET mode='open',revision=revision+1,reason='fixture_open' WHERE scope='all'`)
	require.NoError(t, err)
	require.Error(t, UpgradeSupportDelivery(ctx, db, role), "migration requires every sales scope to remain paused")
}
