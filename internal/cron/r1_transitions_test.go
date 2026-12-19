package cron

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestInboundSafetyRetriesFailureAndCoalescesConcurrentReads(t *testing.T) {
	var audits, native atomic.Int32
	failure := errors.New("inbound_unavailable")
	run := periodicInboundSafety(func(context.Context) error {
		if audits.Add(1) == 1 {
			return failure
		}
		return nil
	}, func(context.Context) error { native.Add(1); return nil })
	require.ErrorIs(t, run(t.Context()), failure)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _ = run(context.Background()) }()
	}
	wg.Wait()
	require.EqualValues(t, 2, audits.Load())
	require.EqualValues(t, 9, native.Load())
}

func TestR1VPNStartupPeriodicWithoutRedisOrLegacyServices(t *testing.T) {
	calls := make(chan struct{}, 3)
	s := NewScheduler(nil, nil, nil, nil, nil)
	s.r1VPN = func(ctx context.Context) error {
		_, ok := ctx.Deadline()
		if !ok {
			panic("unbounded transition tick")
		}
		calls <- struct{}{}
		return nil
	}
	require.Error(t, s.SetR1Transitions(nil, nil))
	s.Start()
	defer s.Stop()
	for i := 0; i < 2; i++ {
		select {
		case <-calls:
		case <-time.After(7 * time.Second):
			t.Fatal("startup/periodic tick missing")
		}
	}
	// Nil legacy dependencies would panic if an unrelated production job ran.
}

func TestR1NotificationTickRunsAfterNativeFailure(t *testing.T) {
	scheduler := NewScheduler(nil, nil, nil, nil, nil)
	calls := []string{}
	scheduler.r1VPN = func(context.Context) error { calls = append(calls, "native"); return context.DeadlineExceeded }
	require.NoError(t, scheduler.SetR1Notifications(func(context.Context) error { calls = append(calls, "notification"); return nil }))
	require.ErrorIs(t, scheduler.RunR1Once(context.Background()), context.DeadlineExceeded)
	require.Equal(t, []string{"native", "notification"}, calls)
	require.Error(t, scheduler.SetR1Notifications(func(context.Context) error { return nil }))
}

func TestR1SlowNativeAndDeliveryLoopsAreIndependent(t *testing.T) {
	s := NewScheduler(nil, nil, nil, nil, nil)
	native := make(chan struct{}, 1)
	notice := make(chan struct{}, 1)
	release := make(chan struct{})
	s.r1VPN = func(ctx context.Context) error {
		select {
		case native <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	require.NoError(t, s.SetR1Notifications(func(context.Context) error {
		select {
		case notice <- struct{}{}:
		default:
		}
		return nil
	}))
	s.Start()
	defer s.Stop()
	defer close(release)
	for _, ch := range []chan struct{}{native, notice} {
		select {
		case <-ch:
		case <-time.After(time.Second):
			t.Fatal("native backlog blocked notification loop")
		}
	}
}
