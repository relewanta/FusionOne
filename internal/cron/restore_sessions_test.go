package cron

import (
	"context"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"testing"
)

func TestRestoreSchedulerClosesSourcesNativeAndNotifications(t *testing.T) {
	s := NewScheduler(nil, nil, nil, nil, nil)
	calls := 0
	s.r1VPN = func(context.Context) error { calls++; return nil }
	s.r1Notifications = func(context.Context) error { calls++; return nil }
	s.r1RestoreCheck = func(context.Context) error { return auth.ErrRestoreSession }
	require.ErrorIs(t, s.RunR1Once(t.Context()), auth.ErrRestoreSession)
	require.Zero(t, calls)
	s.r1RestoreCheck = func(context.Context) error { return nil }
	require.NoError(t, s.RunR1Once(t.Context()))
	require.Equal(t, 2, calls)
}
