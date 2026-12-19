package entitlement

import (
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestAllocationHydrationPreservesSourceAndReplay(t *testing.T) {
	now := time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC)
	source := Source{Kind: "trial", Ref: "trial/account", Actor: "fixture-service", Reason: "fixture-approved"}
	l, err := New("account", FixedAllocationClock{now})
	require.NoError(t, err)
	require.Equal(t, "granted", l.GrantNonpaid(source, "common", 1).Code)
	old := l.View().Periods
	hydrated, err := NewAllocationLedger("account", FixedAllocationClock{now.Add(24 * time.Hour)}, old, nil)
	require.NoError(t, err)
	require.Equal(t, "replayed", hydrated.GrantNonpaid(source, "common", 1).Code)
	require.Len(t, hydrated.View().Periods, 1)
	conflict := source
	conflict.Reason = "different"
	require.Equal(t, "replay_conflict", hydrated.GrantNonpaid(conflict, "common", 1).Code)
	require.EqualValues(t, 0, hydrated.CapAt(now.Add(24*time.Hour)))
	require.EqualValues(t, 3, hydrated.CapAt(now))
	old[0].PolicyID = "mutated"
	require.Equal(t, "common", hydrated.View().Periods[0].PolicyID)
}
func TestAllocationHydrationRejectsOverlapAndInvalidSources(t *testing.T) {
	now := time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC)
	p := Period{Source: Source{Kind: "operator", Ref: "one", Actor: "fixture", Reason: "approved"}, PolicyID: "policy", Days: 1, Devices: 3, Start: now, End: now.Add(24 * time.Hour), AllocatedStart: now, AllocatedEnd: now.Add(24 * time.Hour), AllocatedAt: now}
	mutations := map[string]func(*Period){"unknown": func(p *Period) { p.Source.Kind = "unknown" }, "paid_missing_order": func(p *Period) { p.Source.Kind = "paid" }, "nonpaid_order": func(p *Period) { p.Source.OrderID = "fake" }, "free_device": func(p *Period) { p.Devices = 4 }, "zero": func(p *Period) { p.End = p.Start }, "bounds": func(p *Period) { p.AllocatedEnd = p.AllocatedStart }, "actor": func(p *Period) { p.Source.Actor = "" }}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			v := p
			mutate(&v)
			_, err := NewAllocationLedger("account", FixedAllocationClock{now}, []Period{v}, nil)
			require.Error(t, err)
		})
	}
	next := p
	next.Source.Ref = "two"
	_, err := NewAllocationLedger("account", FixedAllocationClock{now}, []Period{p, next}, nil)
	require.Error(t, err)
	next.Start = p.End
	next.End = next.Start.Add(24 * time.Hour)
	_, err = NewAllocationLedger("account", FixedAllocationClock{now}, []Period{p, next}, nil)
	require.NoError(t, err)
	_, err = NewAllocationLedger("account", FixedAllocationClock{now}, []Period{p}, []Addon{{OrderID: "addon", PeriodRef: p.Source.Key(), Quantity: 1, Start: p.Start, End: p.End.Add(time.Microsecond)}})
	require.Error(t, err)
}
