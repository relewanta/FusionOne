package v1candidate

import (
	"context"
	"reflect"
	"remnawave-fusion/internal/auth"
	"time"
)

// RestoreVPNDriver fences the actual native callback, not the scheduler tick.
// The queue's claim/completion transactions acquire exclusive policy locks and
// must remain outside this shared fence. Completion still authenticates current
// generation/identity/restore epoch; callback success is not an applied receipt.
// The underlying driver must not acquire the exclusive inbound-policy lock.
type RestoreVPNDriver struct {
	source *RestoreSessionReader
	base   VPNDriver
	now    func() time.Time
	slots  chan struct{}
}

func NewRestoreVPNDriver(source *RestoreSessionReader, base VPNDriver, now func() time.Time) (*RestoreVPNDriver, error) {
	if source == nil || source.db == nil || base == nil || (reflect.ValueOf(base).Kind() == reflect.Pointer && reflect.ValueOf(base).IsNil()) || now == nil {
		return nil, auth.ErrRestoreSession
	}
	if _, nested := base.(*RestoreVPNDriver); nested {
		return nil, auth.ErrRestoreSession
	}
	return &RestoreVPNDriver{source: source, base: base, now: now, slots: make(chan struct{}, 2)}, nil
}
func (d *RestoreVPNDriver) Ready(ctx context.Context) error {
	p, err := d.source.ReadSessionPolicy(ctx)
	if err != nil || p.Available(d.now()) != nil {
		return auth.ErrRestoreSession
	}
	return d.base.Ready(ctx)
}

func (d *RestoreVPNDriver) DispatchBudget() time.Duration {
	if d != nil {
		if bounded, ok := d.base.(VPNDispatchBudget); ok {
			return bounded.DispatchBudget()
		}
	}
	return 0
}
func (d *RestoreVPNDriver) invoke(ctx context.Context, s VPNWriteScope, resolve bool, current *VPNDesired, observe bool) (VPNCompletion, error) {
	var result VPNCompletion
	resolution := resolve || current != nil || observe
	// Each callback holds a shared fence connection while its durable dispatch
	// uses a second connection. Bound fan-out BEFORE acquiring the fence.
	if d.slots == nil {
		return result, ErrVPNUnavailable
	}
	select {
	case d.slots <- struct{}{}:
		defer func() { <-d.slots }()
	case <-ctx.Done():
		return result, ctx.Err()
	}
	epoch := s.RestoreEpoch
	if resolution {
		// Resolution observes the original attempt, never re-dispatches its write.
		// The current recovery fence authorizes this diagnostic RPC; Complete still
		// compares the ORIGINAL attempt epoch before advancing applied state.
		p, err := d.source.ReadSessionPolicy(ctx)
		if err != nil || p.Available(d.now()) != nil {
			return result, auth.ErrRestoreSession
		}
		epoch = p.Epoch
	}
	err := d.source.WithCurrentEpoch(ctx, epoch, d.now(), func(bound context.Context) error {
		if err := d.authorizeDispatch(bound, s, resolution); err != nil {
			return err
		}
		var err error
		if resolve {
			result, err = d.base.Resolve(bound, s)
		} else if observe {
			observer, ok := d.base.(VPNCurrentStateObserver)
			if !ok {
				return ErrVPNUnavailable
			}
			result, err = observer.ObserveCurrent(bound, s, *current)
		} else if current != nil {
			observer, ok := d.base.(VPNCurrentTargetResolver)
			if !ok {
				return ErrVPNUnavailable
			}
			result, err = observer.ResolveCurrent(bound, s, *current)
		} else {
			result, err = d.base.Write(bound, s)
		}
		return err
	})
	return result, err
}
func (d *RestoreVPNDriver) Write(ctx context.Context, s VPNWriteScope) (VPNCompletion, error) {
	return d.invoke(ctx, s, false, nil, false)
}
func (d *RestoreVPNDriver) Resolve(ctx context.Context, s VPNWriteScope) (VPNCompletion, error) {
	return d.invoke(ctx, s, true, nil, false)
}
func (d *RestoreVPNDriver) ResolveCurrent(ctx context.Context, s VPNWriteScope, current VPNDesired) (VPNCompletion, error) {
	return d.invoke(ctx, s, false, &current, false)
}
func (d *RestoreVPNDriver) ObserveCurrent(ctx context.Context, s VPNWriteScope, current VPNDesired) (VPNCompletion, error) {
	return d.invoke(ctx, s, false, &current, true)
}
func (d *RestoreVPNDriver) SupportsCurrentTargetResolution() bool {
	if d == nil {
		return false
	}
	_, ok := d.base.(VPNCurrentTargetResolver)
	return ok
}

// SupportsCurrentStateObservation reports the wrapped driver's real optional
// capability. The wrapper method exists to apply restore fencing, but must not
// make every wrapped driver appear to support stock Panel observations.
func (d *RestoreVPNDriver) SupportsCurrentStateObservation() bool {
	if d == nil || d.base == nil {
		return false
	}
	_, ok := d.base.(VPNCurrentStateObserver)
	return ok
}
func (d *RestoreVPNDriver) VerifyCompletion(s VPNWriteScope, c VPNCompletion) error {
	return d.base.VerifyCompletion(s, c)
}
func (q *VPNQueue) UsesRestoreReader(source *RestoreSessionReader) bool {
	if q == nil || q.periods == nil || source == nil || source.db == nil || q.periods.db != source.db {
		return false
	}
	d, ok := q.driver.(*RestoreVPNDriver)
	return ok && d != nil && d.source == source
}
