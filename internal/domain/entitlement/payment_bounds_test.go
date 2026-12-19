package entitlement

import (
	"testing"
	"time"
)

func TestPaymentWithinProvesHalfOpenBoundsWithoutPaidTime(t *testing.T) {
	start := time.Date(2028, 2, 29, 12, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	for _, tc := range []struct {
		name                     string
		paid, confirmed, attempt time.Time
		want                     bool
	}{
		{"provider_at_start", start, time.Time{}, time.Time{}, true},
		{"provider_at_end", end, time.Time{}, time.Time{}, false},
		{"confirmation_before_end", time.Time{}, end.Add(-time.Microsecond), start, true},
		{"confirmation_at_end", time.Time{}, end, start, false},
		{"attempt_before_start", time.Time{}, start.Add(time.Minute), start.Add(-time.Microsecond), false},
		{"clock_reversed", time.Time{}, start, start.Add(time.Microsecond), false},
		{"missing_attempt", time.Time{}, start, time.Time{}, false},
		{"missing_confirmation", time.Time{}, time.Time{}, start, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := PaymentWithin(tc.paid, tc.confirmed, tc.attempt, start, end); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
