package v1candidate

import (
	"database/sql"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func previousRefundTimingDB(t *testing.T) *sql.DB {
	t.Helper()
	db := previousPaymentTimingDB(t)
	exec(t, db, paymentTimingSQL)
	hash, err := catalogHash(t.Context(), db)
	require.NoError(t, err)
	exec(t, db, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2`, preRefundTimingFingerprint(), hash)
	return db
}

func TestRefundTimingUpgradeSQLHeldConcurrentAndRejectsDrift(t *testing.T) {
	db := previousRefundTimingDB(t)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- UpgradeRefundTiming(t.Context(), db) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	require.NoError(t, Verify(t.Context(), db, Fingerprint()))
	other := previousRefundTimingDB(t)
	exec(t, other, `UPDATE security_recovery_state SET recovery_hold=false`)
	require.Error(t, UpgradeRefundTiming(t.Context(), other))
	drift := previousRefundTimingDB(t)
	exec(t, drift, `ALTER TABLE users ADD COLUMN unapproved integer`)
	require.Error(t, UpgradeRefundTiming(t.Context(), drift))
}
