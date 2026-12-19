package cron

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestR1SupportFileLifecycleBoundedAndStopped(t *testing.T) {
	s := NewScheduler(nil, nil, nil, nil, nil)
	require.Error(t, s.SetR1SupportFiles(func(context.Context) error { return nil }))
	s.r1VPN = func(context.Context) error { return nil }
	calls := make(chan context.Context, 1)
	require.NoError(t, s.SetR1SupportFiles(func(ctx context.Context) error { calls <- ctx; return nil }))
	require.Error(t, s.SetR1SupportFiles(func(context.Context) error { return nil }))
	root, cancel := context.WithCancel(t.Context())
	defer cancel()
	require.NoError(t, s.StartR1(root))
	select {
	case ctx := <-calls:
		_, ok := ctx.Deadline()
		require.True(t, ok)
	case <-time.After(2 * time.Second):
		t.Fatal("support GC not started")
	}
	cancel()
	bounded, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	require.NoError(t, s.Drain(bounded))
}
