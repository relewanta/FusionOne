package supportbudget

import (
	"context"
	"github.com/stretchr/testify/require"
	"math"
	"sync"
	"testing"
)

func TestSharedPoolOwnershipCancellationAndBounds(t *testing.T) {
	p := New(1, 128<<20)
	ctx, release, e := p.Slot(context.Background())
	require.NoError(t, e)
	_, _, e = p.Slot(context.Background())
	require.ErrorIs(t, e, ErrBusy)
	_, nested, e := p.Slot(ctx)
	require.NoError(t, e)
	nested()
	_, _, e = p.Slot(context.Background())
	require.ErrorIs(t, e, ErrBusy)
	release()
	release()
	_, r, e := p.Slot(ctx)
	require.NoError(t, e)
	r() // released context cannot bypass admission
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, e = p.Slot(ctx)
	require.ErrorIs(t, e, context.Canceled)
	for _, size := range []int64{-1, math.MaxInt64, 128 << 20} {
		_, _, e = p.Memory(context.Background(), size)
		require.ErrorIs(t, e, ErrBusy)
	}
	ctx, r, e = p.Memory(context.Background(), 100<<20)
	require.NoError(t, e)
	_, nested, e = p.Memory(ctx, 100<<20)
	require.NoError(t, e)
	nested()
	require.EqualValues(t, 101<<20, p.UsedMemory())
	_, _, e = p.Memory(context.Background(), 100<<20)
	require.ErrorIs(t, e, ErrBusy)
	r()
	r()
	require.Zero(t, p.UsedMemory())
}
func TestSharedPoolConcurrentRelease(t *testing.T) {
	p := New(4, 128<<20)
	var wg sync.WaitGroup
	for range 64 {
		wg.Go(func() {
			ctx, r, e := p.Slot(context.Background())
			if e != nil {
				return
			}
			defer r()
			_, m, e := p.Memory(ctx, 20<<20)
			if e == nil {
				defer m()
			}
		})
	}
	wg.Wait()
	require.Zero(t, p.UsedMemory())
	require.Empty(t, p.slots)
}
