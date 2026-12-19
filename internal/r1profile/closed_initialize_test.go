package r1profile

import (
	"database/sql"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

const testOwnerPassword = "Strong-test-fixture-password-23"
const initPolicy = `{"allowed_telegram_ids":[987654321],"owner_approval_ref":"owner_closed_test_fixture"}`

func freshClosedDatabase(t *testing.T) (string, *sql.DB) {
	t.Helper()
	raw := os.Getenv("INTEGRATION_DATABASE_URL")
	if raw == "" {
		t.Skip("isolated PG required")
	}
	u, err := url.Parse(raw)
	require.NoError(t, err)
	require.Equal(t, "postgres", u.Hostname())
	root, err := sql.Open("postgres", raw)
	require.NoError(t, err)
	t.Cleanup(func() { root.Close() })
	name := "fusion_r1_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = root.Exec(`CREATE DATABASE "` + name + `"`)
	require.NoError(t, err)
	t.Cleanup(func() { _, err := root.Exec(`DROP DATABASE "` + name + `"`); require.NoError(t, err) })
	u.Path = "/" + name
	dsn := u.String()
	require.NoError(t, InstallCanonical(t.Context(), dsn))
	require.NoError(t, BootstrapCanonicalOwner(t.Context(), dsn, "test-root", testOwnerPassword))
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	return dsn, db
}
func TestClosedInitializeSQLFreshOnlyReplayAndRestoreCannotRelease(t *testing.T) {
	dsn, db := freshClosedDatabase(t)
	require.ErrorIs(t, InitializeClosedTest(t.Context(), dsn, "test-root", "wrong-password-long-enough", initPolicy), ErrStartup)
	var held bool
	require.NoError(t, db.QueryRow(`SELECT recovery_hold FROM security_recovery_state`).Scan(&held))
	require.True(t, held)
	require.NoError(t, InitializeClosedTest(t.Context(), dsn, "test-root", testOwnerPassword, initPolicy))
	var revision int
	var open int
	var published int
	require.NoError(t, db.QueryRow(`SELECT recovery_hold,revision,(SELECT count(*) FROM sales_policy WHERE mode='open'),(SELECT count(*) FROM legal_current) FROM security_recovery_state`).Scan(&held, &revision, &open, &published))
	require.False(t, held)
	require.Zero(t, open)
	require.Zero(t, published)
	require.NoError(t, InitializeClosedTest(t.Context(), dsn, "test-root", testOwnerPassword, initPolicy))
	var next int
	require.NoError(t, db.QueryRow(`SELECT revision FROM security_recovery_state`).Scan(&next))
	require.Equal(t, revision, next)
	// A subsequent restore of even this EMPTY database must remain held. A prior
	// first-install command can never be replayed as a restore-release operation.
	require.NoError(t, RestoreCanonical(t.Context(), dsn))
	require.ErrorIs(t, InitializeClosedTest(t.Context(), dsn, "test-root", testOwnerPassword, initPolicy), ErrStartup)
	require.NoError(t, db.QueryRow(`SELECT recovery_hold FROM security_recovery_state`).Scan(&held))
	require.True(t, held)
}
func TestClosedInitializeSQLExistingUserAndMissingPolicyDenied(t *testing.T) {
	dsn, db := freshClosedDatabase(t)
	require.ErrorIs(t, InitializeClosedTest(t.Context(), dsn, "test-root", testOwnerPassword, ""), ErrStartup)
	_, err := db.Exec(`INSERT INTO users(id,telegram_id,access_state,revision) VALUES($1,987654321,'enabled',1)`, uuid.NewString())
	require.NoError(t, err)
	require.ErrorIs(t, InitializeClosedTest(t.Context(), dsn, "test-root", testOwnerPassword, initPolicy), ErrStartup)
	var held bool
	var audits int
	require.NoError(t, db.QueryRow(`SELECT recovery_hold,(SELECT count(*) FROM admin_audit WHERE action='closed_test_fresh_initialized') FROM security_recovery_state`).Scan(&held, &audits))
	require.True(t, held)
	require.Zero(t, audits)
}
func TestClosedInitializeRejectsNonTestDSNBeforeConnecting(t *testing.T) {
	for _, dsn := range []string{"postgres://unreachable/production", "postgres://unreachable/fusion_r1_test_x?dbname=production", "postgres://unreachable/fusion_r1_test_x?options=unsafe", "not-a-dsn"} {
		require.ErrorIs(t, InitializeClosedTest(t.Context(), dsn, "test-root", testOwnerPassword, initPolicy), ErrStartup)
	}
}
func TestClosedInitializeSQLConcurrentRestoreRemainsHeld(t *testing.T) {
	dsn, db := freshClosedDatabase(t)
	start := make(chan struct{})
	initializeResult := make(chan error, 1)
	restoreResult := make(chan error, 1)
	go func() {
		<-start
		initializeResult <- InitializeClosedTest(t.Context(), dsn, "test-root", testOwnerPassword, initPolicy)
	}()
	go func() { <-start; restoreResult <- RestoreCanonical(t.Context(), dsn) }()
	close(start)
	// Whichever commits first, the restore cannot be cleared by an old initial
	// bootstrap. Serialization failure of initialization is safe and replayable.
	require.NoError(t, <-restoreResult)
	initErr := <-initializeResult
	require.True(t, initErr == nil || initErr == ErrStartup)
	var held bool
	require.NoError(t, db.QueryRow(`SELECT recovery_hold FROM security_recovery_state`).Scan(&held))
	require.True(t, held)
	require.ErrorIs(t, InitializeClosedTest(t.Context(), dsn, "test-root", testOwnerPassword, initPolicy), ErrStartup)
}
