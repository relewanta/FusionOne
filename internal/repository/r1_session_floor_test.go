package repository

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func staffSessionFloorDB(t *testing.T) (*sql.DB, *Repository) {
	t.Helper()
	dsn := os.Getenv("INTEGRATION_DATABASE_URL")
	if dsn == "" {
		t.Skip("owned SQL fixture required")
	}
	require.Equal(t, "postgres://p014:p014-local-only@postgres:5432/fusion_p014?sslmode=disable&connect_timeout=3", dsn)
	admin, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	name := "fusion_r1_test_session_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.Exec(`CREATE DATABASE ` + name)
	require.NoError(t, err)
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	u.Path = "/" + name
	db, err := sql.Open("postgres", u.String())
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, db.Close())
		_, err := admin.Exec(`DROP DATABASE ` + name)
		require.NoError(t, err)
		require.NoError(t, admin.Close())
	})
	_, err = db.Exec(`CREATE TABLE admin_users(id integer PRIMARY KEY,password_hash text NOT NULL); INSERT INTO admin_users VALUES(1,'fixture-original-hash'); CREATE TABLE session_barriers(kind text,subject text,not_before timestamptz,PRIMARY KEY(kind,subject)); CREATE TABLE revoked_sessions(token_hash text PRIMARY KEY,expires_at timestamptz)`)
	require.NoError(t, err)
	return db, New(db)
}
func TestR1StaffSessionSQLTrustedClockBoundaryRollbackAndConcurrentFloors(t *testing.T) {
	_, repo := staffSessionFloorDB(t)
	ctx := t.Context()
	at := time.Date(2050, 1, 2, 3, 4, 5, 123, time.UTC)
	require.NoError(t, repo.RevokeAllSessionsAt(ctx, "admin", "1", at))
	for _, delta := range []time.Duration{-time.Microsecond, 0, time.Microsecond} {
		denied, err := repo.SessionRevokedAt(ctx, "fixture-only-token", "admin", "1", at.Add(delta), at)
		require.NoError(t, err)
		require.Equal(t, delta <= 0, denied)
	}
	require.NoError(t, repo.RevokeAllSessionsAt(ctx, "admin", "1", at.Add(-time.Hour)))
	require.NoError(t, repo.RevokeAllSessions(ctx, "admin", "1"))
	denied, err := repo.SessionRevokedAt(ctx, "fixture-only-token", "admin", "1", at, at)
	require.NoError(t, err)
	require.True(t, denied, "legacy wall time and clock rollback cannot lower trusted cutoff")
	var wg sync.WaitGroup
	failures := make(chan error, 2)
	for _, offset := range []time.Duration{3 * time.Second, 5 * time.Second} {
		wg.Add(1)
		go func(d time.Duration) {
			defer wg.Done()
			failures <- repo.RevokeAllSessionsAt(context.Background(), "admin", "1", at.Add(d))
		}(offset)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		require.NoError(t, err)
	}
	for _, delta := range []time.Duration{0, time.Microsecond} {
		denied, err := repo.SessionRevokedAt(ctx, "fixture-only-token", "admin", "1", at.Add(5*time.Second+delta), at)
		require.NoError(t, err)
		require.Equal(t, delta == 0, denied)
	}
}
func TestR1StaffSessionSQLPasswordAndTrustedBarrierRollbackAtomically(t *testing.T) {
	db, repo := staffSessionFloorDB(t)
	at := time.Date(2050, 1, 2, 3, 4, 5, 0, time.UTC)
	_, err := db.Exec(`CREATE FUNCTION session_floor_fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture_barrier_failure'; END $$; CREATE TRIGGER session_floor_fault BEFORE INSERT OR UPDATE ON session_barriers FOR EACH ROW EXECUTE FUNCTION session_floor_fault()`)
	require.NoError(t, err)
	require.Error(t, repo.ChangeAdminPasswordAndRevokeAt(t.Context(), 1, "fixture-new-hash", at))
	var stored string
	require.NoError(t, db.QueryRow(`SELECT password_hash FROM admin_users WHERE id=1`).Scan(&stored))
	require.Equal(t, "fixture-original-hash", stored)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM session_barriers`).Scan(&count))
	require.Zero(t, count)
	_, err = db.Exec(`DROP TRIGGER session_floor_fault ON session_barriers`)
	require.NoError(t, err)
	require.NoError(t, repo.ChangeAdminPasswordAndRevokeAt(t.Context(), 1, "fixture-new-hash", at))
	require.NoError(t, db.QueryRow(`SELECT password_hash FROM admin_users WHERE id=1`).Scan(&stored))
	require.Equal(t, "fixture-new-hash", stored)
	denied, err := repo.SessionRevokedAt(t.Context(), "fixture-only-token", "admin", "1", at, at)
	require.NoError(t, err)
	require.True(t, denied)
}
