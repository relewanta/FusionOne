package catalog

import (
	"math"
	"remnawave-fusion/internal/domain/billing"
	"testing"
)

func TestApprovedMonthlyPricesAndOverflow(t *testing.T) {
	for devices, want := range map[int64]int64{3: 19900, 4: 24900, 5: 29900, 6: 34900, 10: 54900} {
		got, err := MonthlyAmountMinor(devices)
		if err != nil || got != want {
			t.Fatalf("devices=%d got=%d err=%v", devices, got, err)
		}
	}
	for _, n := range []int64{math.MinInt64, -1, 0, 2, 11, math.MaxInt64} {
		if _, err := MonthlyAmountMinor(n); err == nil {
			t.Fatalf("invalid/overflow input accepted: %d", n)
		}
	}

}
func TestApprovedMonthlyDraftAndExistingProration(t *testing.T) {
	policy, err := NewPolicy(ServerPolicy{ID: "10000000-0000-4000-8000-000000000001", Revision: 1, IncludedDevices: 3, SquadUUIDs: []string{"10000000-0000-4000-8000-000000000002"}})
	if err != nil {
		t.Fatal(err)
	}
	input := ApplyApprovedMonthlyPricing(ServerOffer{ID: "10000000-0000-4000-8000-000000000003", PolicyID: policy.Snapshot().ID, Revision: 1, Rounding: "half_up", PSPMinimumMinor: 1, SaleState: "available"})
	offer, err := NewOffer(policy, input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = offer.Select(); err == nil {
		t.Fatal("price template silently published")
	}
	money, err := offer.terms.BillingTerms()
	if err != nil {
		t.Fatal(err)
	}
	for _, days := range []int64{0, 1, 15, 30} {
		got, e := billing.Amount(money, 0, 1, days*86400)
		if e != nil {
			t.Fatal(e)
		}
		want := map[int64]int64{0: 0, 1: 167, 15: 2500, 30: 5000}[days]
		if got.AmountMinor != want {
			t.Fatalf("remaining days%d got%d want%d", days, got.AmountMinor, want)
		}
	}
	if input.DurationDays != 30 || input.RateBasisSeconds != 2592000 {
		t.Fatal("monthly UTC basis drift")
	}
}
