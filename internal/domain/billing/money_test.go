package billing

import (
	"testing"
	"time"
)

func TestAmountForDurationNanoseconds(t *testing.T) {
	terms, err := TermsFromServer(ServerTariff{TariffID: "fixture", Revision: 1, PolicyID: "ordinary", SeatRateMinor: 1000000000, RateBasisSeconds: 1, Rounding: "floor", PSPMinimumMinor: 1})
	if err != nil {
		t.Fatal(err)
	}
	v, err := AmountForDuration(terms, 0, 1, time.Nanosecond)
	if err != nil || v.AmountMinor != 1 {
		t.Fatal(v, err)
	}
	if _, err := AmountForDuration(terms, 0, 1, -time.Nanosecond); err != InvalidInput {
		t.Fatal("negative duration", err)
	}
	if _, err := AmountForDuration(Terms{}, 0, 1, time.Second); err != PolicyRequired {
		t.Fatal("hidden policy", err)
	}
}
