package traffic

import "math"

// CounterState is a value, not a provider observation or commercial grant.
// Callers must authenticate source/identity/generation and persist atomically.
// No wall clock, float, reset default or provider capability is inferred here.
type CounterState struct {
	Credited, Billable, Overrun              int64
	RawHighwater, EffectiveHighwater, Offset int64
	PeriodHighwater, LimitedFloor            int64
	LimitedSeen                              bool
	IdentityEpoch, Generation                int64
	// Ceiling is the billable cumulative usage allowed in this quota generation.
	Ceiling int64
	Closed  bool
}

func NewCounterState() CounterState { return CounterState{IdentityEpoch: 1, Closed: true} }
func (s CounterState) valid() bool {
	return s.Credited >= 0 && s.Billable >= 0 && s.Overrun >= 0 && s.RawHighwater >= 0 && s.EffectiveHighwater >= s.RawHighwater && s.PeriodHighwater >= 0 && s.LimitedFloor >= 0 && s.LimitedFloor <= s.EffectiveHighwater && s.Offset >= 0 && s.IdentityEpoch > 0 && s.Generation >= 0 && s.Ceiling >= s.Billable
}
func checkedAdd(a, b int64) (int64, error) {
	if a < 0 || b < 0 || a > math.MaxInt64-b {
		return 0, ErrInvalidCounter
	}
	return a + b, nil
}
func (s CounterState) Remaining() (int64, error) {
	if !s.valid() {
		return 0, ErrInvalidCounter
	}
	return Remaining(s.Credited, s.Billable)
}

// Credit is called only after a source-unique authenticated grant, with the
// previous generation closed by a real terminal/counter barrier. It preserves
// lifetime/billable usage and does not itself create/enforce a native quota.
func (s CounterState) Credit(bytes int64) (CounterState, error) {
	if !s.valid() || !s.Closed || bytes <= 0 {
		return s, ErrInvalidCounter
	}
	n, err := checkedAdd(s.Credited, bytes)
	if err != nil {
		return s, err
	}
	s.Credited = n
	return s, nil
}
func (s CounterState) OpenGeneration() (CounterState, error) {
	if !s.valid() || !s.Closed || s.Generation == math.MaxInt64 {
		return s, ErrInvalidCounter
	}
	s.Generation++
	s.Ceiling = s.Credited
	s.LimitedSeen = false
	s.LimitedFloor = 0
	if s.Ceiling < s.Billable {
		s.Ceiling = s.Billable
	}
	s.Closed = false
	return s, nil
}

type CounterSample struct {
	IdentityEpoch, Generation               int64
	RawLifetime, PeriodCounter, NativeLimit int64
	Limited                                 bool
}

// Observe accepts only the current epoch/generation. A lower lifetime is an
// unresolved reset, never free bytes. LIMITED's missing tail is provisional
// effective usage; catching up raw counters must not bill that same tail again.
func (s CounterState) Observe(v CounterSample) (CounterState, error) {
	previous := s
	if !s.valid() || s.Closed || v.IdentityEpoch != s.IdentityEpoch || v.Generation != s.Generation || v.RawLifetime < s.RawHighwater || v.RawLifetime < 0 || v.PeriodCounter < s.PeriodHighwater || v.NativeLimit <= 0 {
		return previous, ErrInvalidCounter
	}
	effective := v.RawLifetime
	if v.Limited && !s.LimitedSeen {
		floor := effective
		if v.NativeLimit > v.PeriodCounter {
			var err error
			floor, err = checkedAdd(effective, v.NativeLimit-v.PeriodCounter)
			if err != nil {
				return previous, err
			}
		}
		s.LimitedSeen = true
		s.LimitedFloor = floor
	}
	if effective < s.LimitedFloor {
		effective = s.LimitedFloor
	}
	if effective < s.EffectiveHighwater {
		effective = s.EffectiveHighwater
	}
	delta := effective - s.EffectiveHighwater
	allowed := s.Ceiling - s.Billable
	billableDelta := delta
	if billableDelta > allowed {
		billableDelta = allowed
	}
	overrun, err := checkedAdd(s.Overrun, delta-billableDelta)
	if err != nil {
		return previous, err
	}
	billable, err := checkedAdd(s.Billable, billableDelta)
	if err != nil {
		return previous, err
	}
	s.RawHighwater = v.RawLifetime
	s.PeriodHighwater = v.PeriodCounter
	s.EffectiveHighwater = effective
	s.Billable = billable
	s.Overrun = overrun
	return s, nil
}

// CloseGeneration consumes a final counter sample ONLY after the caller has
// authenticated native terminal/quiescence+counter evidence. This pure function
// verifies arithmetic/scope; it is not that authority and must not be exposed
// directly to a client. No new top-up may overtake the old generation's tail.
func (s CounterState) CloseGeneration(final CounterSample) (CounterState, error) {
	n, err := s.Observe(final)
	if err != nil {
		return s, err
	}
	if n.RawHighwater != n.EffectiveHighwater {
		return s, ErrInvalidCounter
	}
	n.Closed = true
	return n, nil
}

// Reissue is sanctioned only after the old identity is physically closed and
// the SQL authority has verified its tombstone. Offset retains accounted raw
// traffic across the new remote lifetime=0; purchased balance never resets.
func (s CounterState) Reissue() (CounterState, error) {
	if !s.valid() || !s.Closed || s.IdentityEpoch == math.MaxInt64 {
		return s, ErrInvalidCounter
	}
	offset, err := checkedAdd(s.Offset, s.EffectiveHighwater)
	if err != nil {
		return s, err
	}
	s.Offset = offset
	s.RawHighwater = 0
	s.EffectiveHighwater = 0
	s.PeriodHighwater = 0
	s.LimitedFloor = 0
	s.LimitedSeen = false
	s.IdentityEpoch++
	return s, nil
}

// NativeAbsoluteLimit is only a plan for a verified NO_RESET adapter. Zero
// remaining is represented by enabled=false, never a native zero/unlimited.
func (s CounterState) NativeAbsoluteLimit(periodCounter int64, subscriptionActive bool) (limit int64, enabled bool, err error) {
	if !s.valid() || periodCounter < s.PeriodHighwater {
		return 0, false, ErrInvalidCounter
	}
	remaining, err := s.Remaining()
	if err != nil || s.Closed || !subscriptionActive || remaining == 0 {
		return 0, false, err
	}
	// Until raw catches up, retain the already-accounted LIMITED tail in the
	// absolute native limit; it grants no additional purchased balance.
	limit, err = checkedAdd(periodCounter, s.EffectiveHighwater-s.RawHighwater)
	if err != nil {
		return 0, false, err
	}
	limit, err = checkedAdd(limit, remaining)
	if err != nil {
		return 0, false, err
	}
	return limit, true, nil
}
