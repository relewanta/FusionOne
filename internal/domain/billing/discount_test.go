package billing

import "testing"

func TestDiscountRoundsWholeRationalOnce(t *testing.T) {
	for mode, want := range map[string]int64{"half_up": 25, "floor": 25, "ceil": 26} {
		terms, err := TermsFromServer(ServerTariff{TariffID: "fixture", Revision: 1, PolicyID: "fixture", SeatRateMinor: 101, RateBasisSeconds: 172800, Rounding: mode, PSPMinimumMinor: 1})
		if err != nil {
			t.Fatal(err)
		}
		got, err := AmountDiscounted(terms, 0, 1, 86400, 50)
		if err != nil || got.AmountMinor != want {
			t.Fatal(mode, got, err)
		}
	}
	terms, _ := TermsFromServer(ServerTariff{TariffID: "fixture", Revision: 1, PolicyID: "fixture", RateBasisSeconds: 1, Rounding: "half_up", PSPMinimumMinor: 2})
	got, err := AmountDiscounted(terms, 101, 0, 0, 99)
	if err != nil || got.AmountMinor != 1 || got.Decision != "below_psp_minimum" {
		t.Fatal(got, err)
	}
	got, err = AmountDiscounted(terms, 101, 0, 0, 100)
	if err != nil || got.Decision != "zero_amount_requires_resolution" {
		t.Fatal(got, err)
	}
	for _, p := range []int64{-1, 0, 101} {
		if _, err = AmountDiscounted(terms, 1, 0, 0, p); err == nil {
			t.Fatal("invalid percent accepted")
		}
	}
}
