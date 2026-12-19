package repository

import (
	"context"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"math"
	"os"
	"testing"
	"time"
)

func TestSupportIngressUTCAtomicRateAndOverflow(t *testing.T) {
	if os.Getenv("INTEGRATION_DATABASE_URL") == "" {
		t.Skip("requires isolated P011/P012 PostgreSQL fixture")
	}
	require.Contains(t, []string{"postgres://p011:p011-local-only@postgres:5432/fusion_p011?sslmode=disable&connect_timeout=3", "postgres://p012:p012-local-only@postgres:5432/fusion_p012?sslmode=disable&connect_timeout=3"}, os.Getenv("INTEGRATION_DATABASE_URL"), "owned lab required")
	db, repo := integrityDB(t)
	ctx := context.Background()
	user := uuid.New()
	_, err := db.Exec(`INSERT INTO users(id) VALUES($1)`, user)
	require.NoError(t, err)
	now := time.Date(2028, 2, 29, 23, 59, 59, 0, time.UTC)
	actor := "user:" + user.String()
	for range 15 {
		require.NoError(t, repo.ReserveSupportIngress(ctx, actor, 1, 100, now.In(time.FixedZone("server", 9*3600))))
	}
	require.ErrorIs(t, repo.ReserveSupportIngress(ctx, actor, 1, 100, now), ErrSupportRate)
	var used int64
	require.NoError(t, db.QueryRow(`SELECT bytes FROM support_upload_usage WHERE user_id=$1 AND day='2028-02-29'`, user).Scan(&used))
	require.EqualValues(t, 15, used, "rate denial rolls back bytes")
	require.NoError(t, repo.ReserveSupportIngress(ctx, actor, 100, 100, now.Add(time.Second))) // midnight/leap day resets
	require.ErrorIs(t, repo.ReserveSupportIngress(ctx, actor, 1, 100, now.Add(time.Second)), ErrSupportUploadQuota)
	require.ErrorIs(t, repo.ReserveSupportIngress(ctx, actor, -1, 100, now), ErrSupportUploadQuota)
	for _, invalid := range []string{"", "anonymous", "user:" + uuid.Nil.String(), "admin:0", "admin:01"} {
		require.Error(t, repo.ReserveSupportIngress(ctx, invalid, 0, 100, now))
	}
	require.NoError(t, repo.ReserveSupportIngress(ctx, "admin:7", math.MaxInt64, math.MaxInt64, now))
	require.Error(t, repo.ReserveSupportIngress(ctx, "admin:7", 1, math.MaxInt64, now))
	require.NoError(t, repo.ReserveSupportIngress(ctx, "admin:8", 1, 100, now))
	for range 14 {
		require.NoError(t, repo.ReserveSupportIngress(ctx, "admin:8", 0, 100, now))
	}
	require.ErrorIs(t, repo.ReserveSupportIngress(ctx, "admin:8", 0, 100, now), ErrSupportRate)
	require.NoError(t, repo.ReserveSupportIngress(ctx, "admin:8", 0, 100, now.Add(time.Minute)))
	require.ErrorIs(t, repo.ReserveSupportIngress(ctx, "admin:8", 0, 100, now.Add(-time.Minute)), ErrSupportRate) // backward clocks cannot reset the window
}
