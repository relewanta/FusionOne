package r1profile

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func migrationFixtureDSN(t *testing.T, c StartupConfig) string {
	t.Helper()
	u, err := url.Parse(c.DatabaseURL)
	require.NoError(t, err)
	u.User = url.UserPassword("p014", "p014-local-only")
	return u.String()
}
func TestCanonicalBootstrapSQLConcurrentReplayNoResetAndPrivilege(t *testing.T) {
	f, c := canonicalStartupFixture(t)
	dsn := migrationFixtureDSN(t, c)
	password := "fixture-owner-password"
	require.ErrorIs(t, BootstrapCanonicalOwner(t.Context(), c.DatabaseURL, "owner", password), ErrStartup)
	for _, pw := range []string{"short", strings.Repeat("x", 73)} {
		require.ErrorIs(t, BootstrapCanonicalOwner(t.Context(), dsn, "owner", pw), ErrStartup)
	}
	start := make(chan struct{})
	results := make(chan error, 4)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results <- BootstrapCanonicalOwner(context.Background(), dsn, "owner", password)
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	for err := range results {
		require.NoError(t, err)
	}
	var count, audit int
	require.NoError(t, f.DB.QueryRow(`SELECT (SELECT count(*) FROM admin_users),(SELECT count(*) FROM admin_audit WHERE action='owner_bootstrap')`).Scan(&count, &audit))
	require.Equal(t, 1, count)
	require.Equal(t, 1, audit)
	require.ErrorIs(t, BootstrapCanonicalOwner(t.Context(), dsn, "other", password), ErrStartup)
	require.ErrorIs(t, BootstrapCanonicalOwner(t.Context(), dsn, "owner", "different-password"), ErrStartup)
	_, err := f.DB.Exec(`UPDATE admin_users SET role='disabled' WHERE login='owner'`)
	require.NoError(t, err)
	require.ErrorIs(t, BootstrapCanonicalOwner(t.Context(), dsn, "owner", password), ErrStartup, "bootstrap cannot restore removed owner authority")
}
func TestCanonicalBootstrapSQLCanceledInsertRollsBack(t *testing.T) {
	f, c := canonicalStartupFixture(t)
	dsn := migrationFixtureDSN(t, c)
	lock, err := f.DB.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer lock.Rollback()
	_, err = lock.Exec(`LOCK TABLE admin_users IN SHARE MODE`)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- BootstrapCanonicalOwner(ctx, dsn, "owner", "fixture-owner-password") }()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for {
		var waiting bool
		require.NoError(t, f.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND query LIKE 'INSERT INTO admin_users%' AND wait_event_type='Lock')`).Scan(&waiting))
		if waiting {
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("bootstrap insert did not reach lock")
		case e := <-done:
			t.Fatalf("bootstrap exited before overlap: %v", e)
		case <-poll.C:
		}
	}
	cancel()
	require.ErrorIs(t, <-done, ErrStartup)
	require.NoError(t, lock.Rollback())
	var count, audit int
	require.NoError(t, f.DB.QueryRow(`SELECT (SELECT count(*) FROM admin_users),(SELECT count(*) FROM admin_audit WHERE action='owner_bootstrap')`).Scan(&count, &audit))
	require.Zero(t, count)
	require.Zero(t, audit)
}
