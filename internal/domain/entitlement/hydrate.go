package entitlement

import (
	"errors"
	"time"
)

// NewAllocationLedger hydrates trusted SQL intervals for the SAME existing
// allocator/activation rules used by the T005 contract. It authenticates no
// payment or actor. The SQL adapter must lock the account, verify source facts
// and return durable replay BEFORE planning a new source.
func NewAllocationLedger(account string, clock Clock, periods []Period, addons []Addon) (*Ledger, error) {
	ledger, err := New(account, clock)
	if err != nil {
		return nil, err
	}
	for _, p := range periods {
		if p.Source.Ref == "" || p.Source.Actor == "" || p.Source.Reason == "" || p.PolicyID == "" || p.Days <= 0 || p.Devices < 3 || p.Start.IsZero() || !p.End.After(p.Start) || p.AllocatedAt.IsZero() || !p.AllocatedEnd.After(p.AllocatedStart) {
			return nil, errors.New("invalid_hydrated_period")
		}
		if p.Source.Kind != "paid" && p.Source.Kind != "trial" && p.Source.Kind != "promo_days" && p.Source.Kind != "automation" && p.Source.Kind != "operator" {
			return nil, errors.New("invalid_hydrated_source")
		}
		if (p.Source.Kind == "paid") != (p.Source.OrderID != "") || (p.Source.Kind != "paid" && p.Devices != 3) {
			return nil, errors.New("invalid_hydrated_source")
		}
		if _, exists := ledger.periods[p.Source.Key()]; exists {
			return nil, errors.New("duplicate_hydrated_source")
		}
		p.Start = utc(p.Start)
		p.End = utc(p.End)
		p.AllocatedStart = utc(p.AllocatedStart)
		p.AllocatedEnd = utc(p.AllocatedEnd)
		p.AllocatedAt = utc(p.AllocatedAt)
		if !p.AppliedAt.IsZero() {
			p.AppliedAt = utc(p.AppliedAt)
		}
		for _, old := range ledger.periods {
			if p.Start.Before(old.End) && old.Start.Before(p.End) {
				return nil, errors.New("overlapping_hydrated_periods")
			}
		}
		ledger.periods[p.Source.Key()] = p
		if p.Source.Kind != "paid" {
			ledger.nonpaidIntent[p.Source.Key()] = fingerprint(struct {
				Source Source
				Policy string
				Days   int64
			}{p.Source, p.PolicyID, p.Days})
		}
	}
	for _, a := range addons {
		p, exists := ledger.periods[a.PeriodRef]
		if !exists || a.OrderID == "" || a.Quantity <= 0 || a.Start.Before(p.Start) || a.End.After(p.End) || !a.End.After(a.Start) {
			return nil, errors.New("invalid_hydrated_addon")
		}
		if _, exists := ledger.addons[a.OrderID]; exists {
			return nil, errors.New("duplicate_hydrated_addon")
		}
		ledger.addons[a.OrderID] = a
	}
	return ledger, nil
}

// FixedAllocationClock is an immutable snapshot captured AFTER the SQL account
// lock, never time.Now or a server timezone-dependent business clock.
type FixedAllocationClock struct{ At time.Time }

func (c FixedAllocationClock) Now() time.Time { return c.At }
