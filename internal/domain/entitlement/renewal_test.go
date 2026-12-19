package entitlement

import (
	"encoding/json"
	"github.com/stretchr/testify/require"
	"os"
	"testing"
	"time"
)

func TestRenewalConfigurationFixtures(t *testing.T) {
	var f struct {
		Scope, Now string
		Cases      []struct {
			ID              string
			CurrentDays     int64 `json:"current_days"`
			CurrentDevices  int64 `json:"current_devices"`
			FutureDevices   int64 `json:"future_devices"`
			FutureNonpaid   bool  `json:"future_nonpaid"`
			SelectedDevices int64 `json:"selected_devices"`
			Want            string
		}
	}
	raw, err := os.ReadFile("../../../testdata/t026-renewal.json")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &f))
	require.Equal(t, "synthetic_only", f.Scope)
	require.Len(t, f.Cases, 5)
	now, err := time.Parse(time.RFC3339, f.Now)
	require.NoError(t, err)
	terms, err := TermsFromServer(ServerTariff{TariffID: "fixture", Revision: 1, PolicyID: "common", BaseMinor: 100, SeatRateMinor: 2, RateBasisSeconds: DaySeconds, Rounding: "half_up", PSPMinimumMinor: 1})
	require.NoError(t, err)
	for _, c := range f.Cases {
		t.Run(c.ID, func(t *testing.T) {
			start := now.Add(-time.Hour)
			end := start.Add(time.Duration(c.CurrentDays) * 24 * time.Hour)
			current := Period{Source: Source{Kind: "paid", Ref: "current", OrderID: "current", Actor: "fixture", Reason: "paid"}, Days: c.CurrentDays, Devices: c.CurrentDevices, PolicyID: "common", Start: start, End: end, AllocatedStart: start, AllocatedEnd: end, AllocatedAt: start}
			periods := []Period{current}
			if c.FutureDevices > 0 {
				next := current
				next.Source.Ref = "future"
				next.Source.OrderID = "future"
				next.Start = end
				next.End = end.Add(24 * time.Hour)
				next.AllocatedStart = next.Start
				next.AllocatedEnd = next.End
				next.Days = 1
				next.Devices = c.FutureDevices
				if c.FutureNonpaid {
					next.Source.Kind = "trial"
					next.Source.OrderID = ""
				}
				periods = append(periods, next)
			}
			l, err := NewAllocationLedger("fixture", FixedAllocationClock{now}, periods, nil)
			require.NoError(t, err)
			before := l.View()
			err = l.CheckPaidConfiguration(terms, c.SelectedDevices)
			if c.Want == "ready" {
				require.NoError(t, err)
			} else {
				require.EqualError(t, err, c.Want)
			}
			require.Equal(t, before, l.View(), "quote check never changes allocated rights")
			require.Equal(t, c.CurrentDevices, l.CapAt(now))
			calc, err := Amount(terms, 100, c.SelectedDevices-3, DaySeconds)
			require.NoError(t, err)
			require.EqualValues(t, 100+2*(c.SelectedDevices-3), calc.AmountMinor, "full new-term price, no retrospective delta")
		})
	}
}
