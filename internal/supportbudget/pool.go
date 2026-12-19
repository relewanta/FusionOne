// Package supportbudget bounds attachment ingestion across every transport.
package supportbudget

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
)

var ErrBusy = errors.New("support upload resources unavailable")

// Default preserves the existing HTTP caps, now shared by bot ingestion too.
var Default = New(4, 128<<20)

type Pool struct {
	slots  chan struct{}
	memory atomic.Int64
	limit  int64
}

func New(slots int, memory int64) *Pool {
	return &Pool{slots: make(chan struct{}, slots), limit: memory}
}
func (p *Pool) UsedMemory() int64 { return p.memory.Load() }

type key struct {
	pool   *Pool
	memory bool
}
type lease struct {
	active atomic.Bool
	size   int64
}

func (p *Pool) acquire(ctx context.Context, size int64, memory bool) (context.Context, func(), error) {
	if err := ctx.Err(); err != nil {
		return ctx, nil, err
	}
	k := key{p, memory}
	if held, ok := ctx.Value(k).(*lease); ok && held.active.Load() && (!memory || held.size >= size) {
		return ctx, func() {}, nil
	}
	if memory {
		if size < 0 || size > p.limit-(1<<20) {
			return ctx, nil, ErrBusy
		}
		cost := size + (1 << 20)
		for {
			used := p.memory.Load()
			if used > p.limit-cost {
				return ctx, nil, ErrBusy
			}
			if p.memory.CompareAndSwap(used, used+cost) {
				break
			}
		}
	} else {
		select {
		case p.slots <- struct{}{}:
		default:
			return ctx, nil, ErrBusy
		}
	}
	held := &lease{size: size}
	held.active.Store(true)
	release := sync.OnceFunc(func() {
		held.active.Store(false)
		if memory {
			p.memory.Add(-size - (1 << 20))
		} else {
			<-p.slots
		}
	})
	return context.WithValue(ctx, k, held), release, nil
}
func (p *Pool) Slot(ctx context.Context) (context.Context, func(), error) {
	return p.acquire(ctx, 0, false)
}
func (p *Pool) Memory(ctx context.Context, size int64) (context.Context, func(), error) {
	return p.acquire(ctx, size, true)
}
