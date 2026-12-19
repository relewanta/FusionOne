package cron

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/logger"
)

func TestR1LogExpiryDuringHoldAndSlowNativeDrains(t *testing.T) {
	var clock atomic.Int64
	start := time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC)
	clock.Store(start.Unix())
	dir := filepath.Join(t.TempDir(), "private-logs")
	logs, err := logger.OpenManagedLogs(dir, func() time.Time { return time.Unix(clock.Load(), 0) })
	require.NoError(t, err)
	defer logs.Close()
	slog.New(logs.Handler(slog.LevelInfo)).Info("fixture")
	clock.Store(start.Add(14*24*time.Hour + time.Minute).Unix())
	s := NewScheduler(nil, nil, nil, nil, nil)
	s.r1VPN = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	s.r1RestoreCheck = func(context.Context) error { return auth.ErrRestoreSession }
	s.SetManagedLogs(logs)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	require.NoError(t, s.StartR1(ctx))
	deadline := time.Now().Add(2 * time.Second)
	for {
		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		expired := false
		for _, e := range entries {
			expired = expired || strings.HasPrefix(e.Name(), "app-")
		}
		if !expired {
			break
		}
		require.True(t, time.Now().Before(deadline), "expiry must not wait for native/restore readiness")
		time.Sleep(time.Millisecond)
	}
	cancel()
	bounded, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	require.NoError(t, s.Drain(bounded))
}
