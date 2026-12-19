package nativepanel

import (
	"context"
	"errors"
	"sort"
	"time"

	"remnawave-fusion/internal/db/v1candidate"
)

// PanelTargetSamples describes bounded control-plane observations ONLY. It is
// not VPNCompletion, Node application ACK, quiescence, or resolution of an
// unknown write. Repeated GETs do not exclude queued or future Panel/Node work.
type PanelTargetSamples struct {
	last        Observation
	reads       int
	consecutive int
	observed    bool
}

func (PanelTargetSamples) String() string            { return "[private Panel samples; no terminal/Node proof]" }
func (PanelTargetSamples) GoString() string          { return "[private Panel samples; no terminal/Node proof]" }
func (s PanelTargetSamples) Reads() int              { return s.reads }
func (s PanelTargetSamples) ConsecutiveMatches() int { return s.consecutive }
func (s PanelTargetSamples) ObservedFor(b Binding, target v1candidate.VPNNativeTarget) bool {
	return s.observed && s.last.Matches(b, target)
}

// ObserveStable returns a control-plane snapshot only after two consecutive
// identical identity-bound reads. It is not a terminal receipt or Node ACK.
func (b *Backend) ObserveStable(ctx context.Context, binding Binding) (Observation, error) {
	var previous Observation
	reads, consecutive := 0, 0
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for reads < 3 {
		if err := ctx.Err(); err != nil {
			return Observation{}, err
		}
		reads++
		current, err := b.reader.Observe(ctx, binding)
		if err != nil {
			return Observation{}, err
		}
		if consecutive > 0 && sameObservation(previous, current) {
			consecutive++
		} else {
			previous, consecutive = current, 1
		}
		if consecutive >= 2 {
			return current, nil
		}
		if reads < 3 {
			timer := time.NewTimer(200 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return Observation{}, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return Observation{}, ErrObservation
}

func sameObservation(a, b Observation) bool {
	if a.bound != b.bound || a.status != b.status || !a.expiry.Equal(b.expiry) || a.bytes != b.bytes || a.strategy != b.strategy || len(a.squads) != len(b.squads) {
		return false
	}
	if (a.devices == nil) != (b.devices == nil) || (a.devices != nil && *a.devices != *b.devices) {
		return false
	}
	x, y := append([]string(nil), a.squads...), append([]string(nil), b.squads...)
	sort.Strings(x)
	sort.Strings(y)
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

// ObserveTarget performs at most three GETs over at most eight seconds. Two
// consecutive exact samples are required. It never invokes Apply or retries a
// PATCH, including after a timeout, lost response, or Backend reconstruction.
func (b *Backend) ObserveTarget(ctx context.Context, binding Binding, target v1candidate.VPNNativeTarget) (PanelTargetSamples, error) {
	var result PanelTargetSamples
	if b == nil || b.reader == nil {
		return result, ErrBinding
	}
	if _, err := BuildUpdate(binding, target); err != nil {
		return result, err
	}
	// Preserve the absolute target throughout asynchronous SDK reads.
	if target.Devices != nil {
		value := *target.Devices
		target.Devices = &value
	}
	if target.Expiry != nil {
		value := *target.Expiry
		target.Expiry = &value
	}
	if target.TrafficLimitBytes != nil {
		value := *target.TrafficLimitBytes
		target.TrafficLimitBytes = &value
	}
	target.Squads = append([]string(nil), target.Squads...)
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for result.reads < 3 {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		result.reads++
		observation, err := b.reader.Observe(ctx, binding)
		if errors.Is(err, ErrBinding) {
			return result, ErrBinding
		}
		if err == nil && observation.Matches(binding, target) {
			result.last = observation
			result.consecutive++
			if result.consecutive == 2 {
				result.observed = true
				return result, nil
			}
		} else {
			result.consecutive = 0
		}
		if result.reads < 3 {
			timer := time.NewTimer(200 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return result, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return result, ErrObservation
}
