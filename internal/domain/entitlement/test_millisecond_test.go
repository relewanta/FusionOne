package entitlement

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMillisecondStartPreservesDurationAndConfirmation(t *testing.T) {
	for _, nanos := range []int{0, 1000, 999000, 1000000, 999999000} {
		t.Run(time.Duration(nanos).String(), func(t *testing.T) {
			at := time.Date(2031, 1, 2, 3, 4, 5, nanos, time.UTC)
			clock := &fixedClock{at: at}
			ledger, err := New("test-owner", clock)
			require.NoError(t, err)
			ledger.EnableMillisecondStart()
			terms, err := TermsFromServer(ServerTariff{TariffID: "fixture", Revision: 1, PolicyID: "common", BaseMinor: 100, SeatRateMinor: 2, RateBasisSeconds: DaySeconds, Rounding: "half_up", PSPMinimumMinor: 1})
			require.NoError(t, err)
			paid := Payment{ID: "payment", OrderID: "order", AccountID: "test-owner", Currency: "RUB", AmountMinor: 100, ConfirmedAt: at, ReceivedAt: at, Verified: true}
			r := ledger.GrantPaid(Source{Kind: "paid", Ref: "source", OrderID: "order", Actor: "fixture", Reason: "test"}, terms, 1, 3, paid)
			require.Equal(t, "granted", r.Code)
			p := ledger.View().Periods[0]
			require.Equal(t, ceilMillisecond(at), p.Start)
			require.Equal(t, 24*time.Hour, p.End.Sub(p.Start))
			require.Equal(t, at, p.AllocatedAt)
			require.True(t, p.NeedsAnchor)
			observed := p.Start.Add(17*time.Second + 123456*time.Microsecond)
			clock.Set(observed)
			require.Equal(t, "applied", ledger.ConfirmActivation(p.Source.Key()).Code)
			p = ledger.View().Periods[0]
			require.Equal(t, paid, ledger.View().Money[0])
			require.Equal(t, ceilMillisecond(observed), p.Start)
			require.Equal(t, observed, p.AppliedAt)
			require.Equal(t, 24*time.Hour, p.End.Sub(p.Start))
			require.Equal(t, "replayed", ledger.ConfirmActivation(p.Source.Key()).Code)
		})
	}
}

func TestMillisecondStartRejectsLegacyBoundsWithoutRewriting(t *testing.T) {
	at := time.Date(2031, 1, 2, 3, 4, 5, 123456000, time.UTC)
	clock := &fixedClock{at: at}
	ledger, err := New("owner", clock)
	require.NoError(t, err)
	terms, err := TermsFromServer(ServerTariff{TariffID: "fixture", Revision: 1, PolicyID: "common", BaseMinor: 100, SeatRateMinor: 2, RateBasisSeconds: DaySeconds, Rounding: "half_up", PSPMinimumMinor: 1})
	require.NoError(t, err)
	paid := Payment{ID: "p1", OrderID: "o1", AccountID: "owner", Currency: "RUB", AmountMinor: 100, PaidAt: at, ConfirmedAt: at, ReceivedAt: at, Verified: true}
	source := Source{Kind: "paid", Ref: "s1", OrderID: "o1", Actor: "fixture", Reason: "verified"}
	require.Equal(t, "granted", ledger.GrantPaid(source, terms, 1, 3, paid).Code)
	original := ledger.View().Periods
	ledger.EnableMillisecondStart()
	clock.Set(at.Add(time.Second))
	result := ledger.ConfirmActivation(source.Key())
	require.Equal(t, "resolution_required", result.Code)
	require.Equal(t, "native_time_precision", result.Reason)
	require.Equal(t, original, ledger.View().Periods)
	paid.ID, paid.OrderID = "p2", "o2"
	source.Ref, source.OrderID = "s2", "o2"
	result = ledger.GrantPaid(source, terms, 1, 3, paid)
	require.Equal(t, "resolution_required", result.Code)
	require.Equal(t, "native_time_precision", result.Reason)
	result = ledger.GrantNonpaid(Source{Kind: "operator", Ref: "bonus", Actor: "owner", Reason: "approved"}, "common", 1)
	require.Equal(t, "resolution_required", result.Code)
	require.Equal(t, "native_time_precision", result.Reason)
	require.Equal(t, original, ledger.View().Periods)
	require.Len(t, ledger.View().Money, 2, "both verified payments remain accounted for")
}

func TestMillisecondStartNonpaidKindsPreserveFullDaysAndReplay(t *testing.T) {
	for _, kind := range []string{"trial", "promo_days", "automation", "operator"} {
		t.Run(kind, func(t *testing.T) {
			at := time.Date(2031, 1, 2, 23, 59, 59, 999999000, time.UTC)
			ledger, err := New("owner", &fixedClock{at: at})
			require.NoError(t, err)
			ledger.EnableMillisecondStart()
			source := Source{Kind: kind, Ref: "source", Actor: "fixture", Reason: "approved"}
			require.Equal(t, "granted", ledger.GrantNonpaid(source, "common", 1).Code)
			p := ledger.View().Periods[0]
			require.Equal(t, ceilMillisecond(at), p.Start)
			require.Equal(t, 24*time.Hour, p.End.Sub(p.Start))
			require.Equal(t, at, p.AllocatedAt)
			require.EqualValues(t, 3, p.Devices)
			require.Equal(t, "replayed", ledger.GrantNonpaid(source, "common", 1).Code)
			require.Len(t, ledger.View().Periods, 1)
			require.Empty(t, ledger.View().Money)
		})
	}
}
