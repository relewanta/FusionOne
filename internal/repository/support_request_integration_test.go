package repository

import (
	"context"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"os"
	"testing"
	"time"
)

func TestSupportRequestLockCancellationAndSingleConnection(t *testing.T) {
	if os.Getenv("INTEGRATION_DATABASE_URL") == "" {
		t.Skip("requires isolated P012 PostgreSQL fixture")
	}
	require.Equal(t, "postgres://p012:p012-local-only@postgres:5432/fusion_p012?sslmode=disable&connect_timeout=3", os.Getenv("INTEGRATION_DATABASE_URL"))
	db, repo := integrityDB(t)
	db.SetMaxOpenConns(3)
	ctx := context.Background()
	key := uuid.NewString()
	name := "user:fixture:" + key
	blocker, err := db.Conn(ctx)
	require.NoError(t, err)
	defer blocker.Close()
	_, err = blocker.ExecContext(ctx, `SELECT pg_advisory_lock(hashtextextended($1,0))`, name)
	require.NoError(t, err)
	waiting, cancel := context.WithCancel(ctx)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		result <- repo.WithSupportRequest(waiting, "user", "fixture", key, "fingerprint", func(*Repository) error { t.Error("cancelled waiter executed command"); return nil })
	}()
	require.Eventually(t, func() bool {
		var count int
		err := db.QueryRow(`SELECT COUNT(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE 'SELECT pg_advisory_lock%'`).Scan(&count)
		return err == nil && count > 0
	}, 2*time.Second, 10*time.Millisecond, "actual SQL lock wait must be observed")
	cancel()
	require.Error(t, <-result)
	_, err = blocker.ExecContext(ctx, `SELECT pg_advisory_unlock(hashtextextended($1,0))`, name)
	require.NoError(t, err)
	require.NoError(t, blocker.Close())
	db.SetMaxOpenConns(1)
	bounded, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	require.NoError(t, repo.WithSupportRequest(bounded, "user", "fixture", key, "fingerprint", func(bound *Repository) error {
		return bound.WithTx(bounded, func(tx *Repository) error { var n int; return tx.db.QueryRowContext(bounded, `SELECT 1`).Scan(&n) })
	}))
	var remaining int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM pg_locks WHERE locktype='advisory' AND database=(SELECT oid FROM pg_database WHERE datname=current_database())`).Scan(&remaining))
	require.Zero(t, remaining, "no leaked session locks after cancellation or success")
}
