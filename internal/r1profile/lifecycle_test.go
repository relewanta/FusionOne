package r1profile

import (
	"context"
	"errors"
	"github.com/stretchr/testify/require"
	"sync/atomic"
	"testing"
	"time"
)

type lifecycleFixtureWorkers struct {
	start func(context.Context) error
	drain func(context.Context) error
}

func (w lifecycleFixtureWorkers) StartR1(ctx context.Context) error { return w.start(ctx) }
func (w lifecycleFixtureWorkers) Drain(ctx context.Context) error   { return w.drain(ctx) }
func TestLifecycleStopsIngressProducersBeforeCancelAndDBLast(t *testing.T) {
	stages := []string{}
	var work context.Context
	ready := make(chan struct{})
	w := lifecycleFixtureWorkers{start: func(ctx context.Context) error { work = ctx; close(ready); return nil }, drain: func(context.Context) error {
		require.ErrorIs(t, work.Err(), context.Canceled)
		stages = append(stages, "drain")
		return nil
	}}
	l, err := NewLifecycle(w, time.Second, func(context.Context) error {
		require.NoError(t, work.Err())
		stages = append(stages, "ingress")
		return nil
	}, func(context.Context) error {
		require.NoError(t, work.Err())
		stages = append(stages, "producers")
		return nil
	}, func() error { stages = append(stages, "db"); return nil })
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- l.Run(ctx) }()
	<-ready
	cancel()
	require.NoError(t, <-done)
	require.Equal(t, []string{"ingress", "producers", "drain", "db"}, stages)
	require.NoError(t, l.Shutdown(context.Background()))
	require.Len(t, stages, 4)
}

func TestLifecycleOpensIngressOnlyAfterWorkersStart(t *testing.T) {
	stages := []string{}
	ctx, cancel := context.WithCancel(context.Background())
	w := lifecycleFixtureWorkers{
		start: func(context.Context) error { stages = append(stages, "workers"); return nil },
		drain: func(context.Context) error { stages = append(stages, "drain"); return nil },
	}
	l, err := NewLifecycle(w, time.Second, func(context.Context) error { stages = append(stages, "stop-ingress"); return nil }, nil, func() error { stages = append(stages, "db"); return nil })
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() {
		done <- l.RunWithStart(ctx, func() error {
			stages = append(stages, "open-ingress")
			cancel()
			return nil
		})
	}()
	require.NoError(t, <-done)
	require.Equal(t, []string{"workers", "open-ingress", "stop-ingress", "drain", "db"}, stages)
}

func TestLifecycleDoesNotOpenIngressWhenWorkerStartFails(t *testing.T) {
	ctx := context.Background()
	w := lifecycleFixtureWorkers{start: func(context.Context) error { return errors.New("worker start failed") }, drain: func(context.Context) error { return nil }}
	closed := false
	l, err := NewLifecycle(w, time.Second, nil, nil, func() error { closed = true; return nil })
	require.NoError(t, err)
	opened := false
	require.Error(t, l.RunWithStart(ctx, func() error { opened = true; return nil }))
	require.False(t, opened)
	require.True(t, closed)
}
func TestLifecycleBoundedDrainTimeoutNeverClosesActiveDB(t *testing.T) {
	ready := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	var closed atomic.Bool
	w := lifecycleFixtureWorkers{start: func(context.Context) error { close(ready); return nil }, drain: func(context.Context) error { <-release; return nil }}
	l, err := NewLifecycle(w, 100*time.Millisecond, nil, nil, func() error { closed.Store(true); return nil })
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- l.Run(ctx) }()
	<-ready
	cancel()
	select {
	case err := <-done:
		require.True(t, errors.Is(err, context.DeadlineExceeded))
	case <-time.After(time.Second):
		t.Fatal("unbounded drain")
	}
	require.False(t, closed.Load())
}
