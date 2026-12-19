package entitlement

import (
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestSavedAddonQuoteReusesExactContractAndRejectsMutation(t *testing.T) {
	now := time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC)
	clock := &fixedClock{at: now}
	l, err := New("account", clock)
	require.NoError(t, err)
	p := Source{Kind: "operator", Ref: "free", Actor: "owner", Reason: "fixture"}
	require.Equal(t, "granted", l.GrantNonpaid(p, "common", 1).Code)
	// A saved quote cannot turn a nonpaid period into an eligible paid source.
	_, err = l.QuoteAddon("addon", Selection{Quantity: 1}, now.Add(time.Hour))
	require.EqualError(t, err, "active_paid_period_required")
	paid, err := New("paid-account", clock)
	require.NoError(t, err)
	terms, err := TermsFromServer(ServerTariff{TariffID: "fixture", Revision: 1, PolicyID: "common", BaseMinor: 100, SeatRateMinor: 101, RateBasisSeconds: DaySeconds, Rounding: "half_up", PSPMinimumMinor: 1})
	require.NoError(t, err)
	result := paid.GrantPaid(Source{Kind: "paid", Ref: "base", OrderID: "base", Actor: "fixture", Reason: "verified"}, terms, 1, 3, Payment{ID: "paid", OrderID: "base", AccountID: "paid-account", Currency: "RUB", AmountMinor: 100, PaidAt: now, ReceivedAt: now, Verified: true})
	require.Equal(t, "granted", result.Code)
	quote, err := paid.QuoteAddon("addon", Selection{Quantity: 1}, now.Add(time.Hour))
	require.NoError(t, err)
	saved := quote.Snapshot()
	restored, err := RestoreAddonQuoteFromServer(saved)
	require.NoError(t, err)
	require.Equal(t, quote.Hash(), restored.Hash())
	bad := saved
	bad.Quantity++
	_, err = RestoreAddonQuoteFromServer(bad)
	require.Error(t, err)
	clock.Set(now.Add(time.Second))
	applied := paid.ApplyAddon(restored, Payment{ID: "addon-paid", OrderID: "addon", AccountID: "paid-account", Currency: "RUB", AmountMinor: 101, PaidAt: now, ReceivedAt: clock.Now(), Verified: true})
	require.Equal(t, "granted", applied.Code)
	require.Equal(t, result.End, applied.End)
	require.EqualValues(t, 4, paid.CapAt(clock.Now()))
}
