package v1candidate

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFreshSupportUpgradeSQLConcurrentReplayPreservesHold(t *testing.T) {
	db := staffUpgradeDB(t, true, "fresh_bootstrap_")
	exec(t, db, staffSecuritySQL)
	exec(t, db, supportSQL)
	source := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL + supportSQL))
	catalog, err := catalogHash(t.Context(), db)
	require.NoError(t, err)
	exec(t, db, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2`, hex.EncodeToString(source[:]), catalog)
	exec(t, db, `INSERT INTO security_recovery_state VALUES(true,$1,true,NULL,1)`, id(91201))
	var before string
	require.NoError(t, db.QueryRow(`SELECT row_to_json(s)::text FROM security_recovery_state s`).Scan(&before))
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); results <- UpgradeFreshSupport(t.Context(), db) }()
	}
	wg.Wait()
	close(results)
	for err := range results {
		require.NoError(t, err)
	}
	require.NoError(t, Verify(t.Context(), db, Fingerprint()))
	var after string
	require.NoError(t, db.QueryRow(`SELECT row_to_json(s)::text FROM security_recovery_state s`).Scan(&after))
	require.Equal(t, before, after)
	require.NoError(t, UpgradeFreshSupport(t.Context(), db))
}

func TestFreshSupportUpgradeSQLRejectsOccupiedUnheldAndDrift(t *testing.T) {
	for _, condition := range []string{"occupied", "unheld", "drift", "unknown_source"} {
		t.Run(condition, func(t *testing.T) {
			db := staffUpgradeDB(t, true, "fresh_bootstrap_")
			exec(t, db, staffSecuritySQL)
			exec(t, db, supportSQL)
			source := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL + supportSQL))
			catalog, err := catalogHash(t.Context(), db)
			require.NoError(t, err)
			exec(t, db, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2`, hex.EncodeToString(source[:]), catalog)
			exec(t, db, `INSERT INTO security_recovery_state VALUES(true,$1,$2,NULL,1)`, id(91202), condition != "unheld")
			switch condition {
			case "occupied":
				exec(t, db, `INSERT INTO users(id,access_state,revision) VALUES($1,'enabled',1)`, id(91203))
			case "drift":
				exec(t, db, `CREATE TABLE unexpected_bootstrap_table(id integer)`)
			case "unknown_source":
				exec(t, db, `UPDATE schema_fingerprint SET source_hash=repeat('f',64)`)
			}
			require.Error(t, UpgradeFreshSupport(t.Context(), db))
			var applied bool
			require.NoError(t, db.QueryRow(`SELECT to_regclass('public.support_templates') IS NOT NULL`).Scan(&applied))
			require.False(t, applied)
		})
	}
}
