package cron

import (
	"context"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestR1InitialProvisionFailureDoesNotStarveNativeSafety(t *testing.T) {
	s := NewScheduler(nil, nil, nil, nil, nil)
	var calls []string
	s.r1Provision = func(context.Context) error { calls = append(calls, "provision"); return context.DeadlineExceeded }
	s.r1VPN = func(context.Context) error { calls = append(calls, "native"); return nil }
	require.ErrorIs(t, s.RunR1Once(t.Context()), context.DeadlineExceeded)
	require.Equal(t, []string{"provision", "native"}, calls)
	calls = nil
	s.r1RestoreCheck = func(context.Context) error { return context.Canceled }
	require.ErrorIs(t, s.RunR1Once(t.Context()), context.Canceled)
	require.Empty(t, calls)
}

func TestR1QuotaFailureRunsAfterNativeAndCannotStarveSafety(t *testing.T) {
	s := NewScheduler(nil, nil, nil, nil, nil)
	var calls []string
	s.r1VPN = func(context.Context) error { calls = append(calls, "native"); return nil }
	s.r1Quota = func(context.Context) error { calls = append(calls, "quota"); return context.DeadlineExceeded }
	require.ErrorIs(t, s.RunR1Once(t.Context()), context.DeadlineExceeded)
	require.Equal(t, []string{"native", "quota"}, calls)
	s.r1RestoreCheck = func(context.Context) error { return context.Canceled }
	calls = nil
	require.ErrorIs(t, s.RunR1Once(t.Context()), context.Canceled)
	require.Empty(t, calls)
}
