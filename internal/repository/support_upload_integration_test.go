package repository

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestReserveSupportUploadDailyQuota(t *testing.T) {
	database, repo := integrityDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	user, other := uuid.New(), uuid.New()
	_, err := database.ExecContext(ctx, `INSERT INTO users(id) VALUES($1),($2)`, user, other)
	require.NoError(t, err)
	const limit int64 = 12 << 20
	// Yesterday's traffic must not consume today's quota.
	_, err = database.ExecContext(ctx, `INSERT INTO support_upload_usage(user_id,day,bytes) VALUES($1,CURRENT_DATE-1,$2)`, user, limit)
	require.NoError(t, err)
	require.NoError(t, repo.ReserveSupportUpload(ctx, user, 5<<20, limit))
	require.NoError(t, repo.ReserveSupportUpload(ctx, user, 7<<20, limit))
	require.ErrorIs(t, repo.ReserveSupportUpload(ctx, user, 1, limit), ErrSupportUploadQuota)
	var used int64
	require.NoError(t, database.QueryRowContext(ctx, `SELECT bytes FROM support_upload_usage WHERE user_id=$1 AND day=CURRENT_DATE`, user).Scan(&used))
	require.Equal(t, limit, used, "a rejected upload must not increase usage")
	require.NoError(t, repo.ReserveSupportUpload(ctx, other, 1, limit), "users have separate quotas")
}

func TestReserveSupportUploadRejectsOversizedFirstUpload(t *testing.T) {
	database, repo := integrityDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	user := uuid.New()
	_, err := database.ExecContext(ctx, `INSERT INTO users(id) VALUES($1)`, user)
	require.NoError(t, err)
	require.ErrorIs(t, repo.ReserveSupportUpload(ctx, user, 1025, 1024), ErrSupportUploadQuota)
	var rows int
	require.NoError(t, database.QueryRowContext(ctx, `SELECT COUNT(*) FROM support_upload_usage WHERE user_id=$1`, user).Scan(&rows))
	require.Zero(t, rows)
	require.NoError(t, repo.ReserveSupportUpload(ctx, user, 1024, 1024))
}

func TestReserveSupportUploadUsesInt64Quota(t *testing.T) {
	database, repo := integrityDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	user := uuid.New()
	_, err := database.ExecContext(ctx, `INSERT INTO users(id) VALUES($1)`, user)
	require.NoError(t, err)
	const used int64 = 5 << 30
	const added int64 = 1 << 20
	_, err = database.ExecContext(ctx, `INSERT INTO support_upload_usage(user_id,bytes) VALUES($1,$2)`, user, used)
	require.NoError(t, err)
	require.NoError(t, repo.ReserveSupportUpload(ctx, user, added, used+added))
	var actual int64
	require.NoError(t, database.QueryRowContext(ctx, `SELECT bytes FROM support_upload_usage WHERE user_id=$1 AND day=CURRENT_DATE`, user).Scan(&actual))
	require.Equal(t, used+added, actual)
}

func TestReserveSupportUploadConcurrentRequestsCannotExceedQuota(t *testing.T) {
	database, repo := integrityDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	user := uuid.New()
	_, err := database.ExecContext(ctx, `INSERT INTO users(id) VALUES($1)`, user)
	require.NoError(t, err)
	const requests = 16
	const allowed = 5
	const size int64 = 256 << 10
	errorsFound := make(chan error, requests)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for range requests {
		workers.Go(func() {
			<-start
			errorsFound <- repo.ReserveSupportUpload(ctx, user, size, allowed*size)
		})
	}
	close(start)
	workers.Wait()
	close(errorsFound)
	successes := 0
	for err := range errorsFound {
		if err == nil {
			successes++
		} else if !errors.Is(err, ErrSupportUploadQuota) {
			t.Errorf("unexpected upload reservation error: %v", err)
		}
	}
	require.Equal(t, allowed, successes)
	var used int64
	require.NoError(t, database.QueryRowContext(ctx, `SELECT bytes FROM support_upload_usage WHERE user_id=$1 AND day=CURRENT_DATE`, user).Scan(&used))
	require.Equal(t, allowed*size, used)
}
