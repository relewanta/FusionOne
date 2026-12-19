package orderdraft

import (
	"encoding/json"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/billing"
)

func TestAddonMoneyFixtures(t *testing.T) {
	var f struct {
		Scope string
		Cases []struct {
			ID              string
			Rate            string `json:"rate_minor"`
			Quantity        string `json:"quantity"`
			Remaining       string `json:"remaining_ns"`
			Basis           string `json:"basis_seconds"`
			Policy          string `json:"rounding_policy"`
			Minimum         string `json:"psp_minimum_minor"`
			Amount          string `json:"amount_minor"`
			Decision, Error string
		}
	}
	raw, err := os.ReadFile("../../../testdata/t027-addon-money.json")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &f))
	require.Equal(t, "synthetic_only", f.Scope)
	parse := func(s string) int64 { n, err := strconv.ParseInt(s, 10, 64); require.NoError(t, err); return n }
	for _, c := range f.Cases {
		t.Run(c.ID, func(t *testing.T) {
			terms, err := billing.TermsFromServer(billing.ServerTariff{TariffID: "fixture", Revision: 1, PolicyID: "common", SeatRateMinor: parse(c.Rate), RateBasisSeconds: parse(c.Basis), Rounding: c.Policy, PSPMinimumMinor: parse(c.Minimum)})
			var result billing.Calculation
			if err == nil {
				result, err = billing.AmountForDuration(terms, 0, parse(c.Quantity), time.Duration(parse(c.Remaining)))
			}
			if c.Error != "" {
				require.EqualError(t, err, c.Error)
			} else {
				require.NoError(t, err)
				require.Equal(t, c.Amount, strconv.FormatInt(result.AmountMinor, 10))
				require.Equal(t, c.Decision, result.Decision)
			}
		})
	}
}
func addonBasisFixture() AddonBasis {
	now := time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC)
	return AddonBasis{OwnerID: "10000000-0000-0000-0000-000000000001", PeriodID: "10000000-0000-0000-0000-000000000002", SourceOrderID: "10000000-0000-0000-0000-000000000003", PeriodRevision: 2, AnchorVersion: 1, BaseLimit: 3, PeriodStart: now.Add(-24 * time.Hour), PeriodEnd: now.Add(24 * time.Hour), QuotedAt: now, ValidUntil: now.Add(time.Minute)}
}
func TestAddonFrozenSnapshotAndRecoveryBinding(t *testing.T) {
	terms, limits := quoteFixture(t, 2, "half_up")
	basis := addonBasisFixture()
	quote, err := DeviceExtension(terms, 1, basis, limits)
	require.NoError(t, err)
	require.EqualValues(t, 51, quote.Snapshot().AmountMinor)
	restored, err := Restore(quote.Bytes(), quote.Hash())
	require.NoError(t, err)
	require.Equal(t, quote.Hash(), restored.Hash())
	_, err = VerifyRecoverySnapshot("device_extension", 1, quote.Bytes(), quote.Hash(), 1, 51, "RUB")
	require.NoError(t, err)
	_, err = VerifyRecoverySnapshot("ordinary_period", 1, quote.Bytes(), quote.Hash(), 1, 51, "RUB")
	require.Error(t, err)
	_, err = VerifyRecoverySnapshot("device_extension", 1, quote.Bytes(), quote.Hash(), 2, 51, "RUB")
	require.Error(t, err)
	changed := quote.Snapshot()
	changed.Addon.PeriodEnd = changed.Addon.PeriodEnd.Add(364 * 24 * time.Hour)
	raw, _ := json.Marshal(changed)
	_, err = Restore(raw, quote.Hash())
	require.Error(t, err)
	detached := quote.Snapshot()
	detached.Addon.BaseLimit = 9
	require.EqualValues(t, 3, quote.Snapshot().Addon.BaseLimit)
	basis.ValidUntil = basis.PeriodEnd.Add(time.Microsecond)
	_, err = DeviceExtension(terms, 1, basis, limits)
	require.ErrorIs(t, err, ErrExpired)
	ordinary, err := Ordinary(terms, 3, limits)
	require.NoError(t, err)
	require.NotContains(t, string(ordinary.Bytes()), "addon", "existing ordinary encoding remains unchanged")
}
func TestAddonMinimumCapAndExactEndFailClosed(t *testing.T) {
	terms, limits := quoteFixture(t, 2, "floor")
	b := addonBasisFixture()
	b.QuotedAt = b.PeriodEnd.Add(-time.Microsecond)
	b.ValidUntil = b.PeriodEnd
	_, err := DeviceExtension(terms, 1, b, limits)
	require.EqualError(t, err, "zero_amount_requires_resolution")
	b = addonBasisFixture()
	_, err = DeviceExtension(terms, 8, b, limits)
	require.EqualError(t, err, "device_cap_exceeded")
	b.QuotedAt = b.PeriodEnd
	b.ValidUntil = b.PeriodEnd
	_, err = DeviceExtension(terms, 1, b, limits)
	require.ErrorIs(t, err, ErrExpired)
}
