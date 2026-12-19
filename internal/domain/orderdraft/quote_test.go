package orderdraft

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/catalog"
)

func quoteFixture(t *testing.T, days int64, rounding string) (catalog.OwnedTerms, Limits) {
	t.Helper()
	p, err := catalog.NewPolicy(catalog.ServerPolicy{ID: "30000000-0000-4000-8000-000000000001", Revision: 1, IncludedDevices: 3, SquadUUIDs: []string{"40000000-0000-4000-8000-000000000001"}})
	require.NoError(t, err)
	offer, err := catalog.NewOffer(p, catalog.ServerOffer{ID: "50000000-0000-4000-8000-000000000001", PolicyID: p.Snapshot().ID, Revision: 1, DurationDays: days, BaseMinor: 101, SeatRateMinor: 101, RateBasisSeconds: 172800, PSPMinimumMinor: 1, IncludedDevices: 3, Currency: "RUB", SaleState: "available", Rounding: rounding})
	require.NoError(t, err)
	terms, err := offer.Select()
	require.NoError(t, err)
	return terms, Limits{DeviceMaximumKnown: true, PSPMaximumKnown: true, DeviceMaximum: 10, PSPMaximumMinor: 100000, DeviceEvidenceRef: "synthetic-device-capability", PSPEvidenceRef: "synthetic-merchant-capability"}
}
func TestDraftExactQuoteAndRequiredLimits(t *testing.T) {
	for mode, expected := range map[string]int64{"half_up": 152, "floor": 151, "ceil": 152} {
		t.Run(mode, func(t *testing.T) {
			terms, limits := quoteFixture(t, 1, mode)
			q, err := Ordinary(terms, 4, limits)
			require.NoError(t, err)
			require.Equal(t, expected, q.Snapshot().AmountMinor)
		})
	}
	terms, limits := quoteFixture(t, 1, "half_up")
	for _, devices := range []int64{0, 2, 11} {
		_, err := Ordinary(terms, devices, limits)
		require.ErrorIs(t, err, ErrInvalid)
	}
	unknown := limits
	unknown.DeviceMaximumKnown = false
	_, err := Ordinary(terms, 4, unknown)
	require.ErrorIs(t, err, ErrCapabilityRequired)
	limits.PSPMaximumMinor = 100
	_, err = Ordinary(terms, 3, limits)
	require.EqualError(t, err, "above_psp_maximum")
	s := terms.Snapshot()
	s.PSPMinimumMinor = 102
	offer, err := catalog.NewOffer(mustPolicy(t, s.Policy), catalog.ServerOffer{ID: s.OfferID, PolicyID: s.Policy.ID, Revision: 1, DurationDays: 1, BaseMinor: 101, SeatRateMinor: 0, RateBasisSeconds: 86400, PSPMinimumMinor: 102, IncludedDevices: 3, Currency: "RUB", SaleState: "available", Rounding: "half_up"})
	require.NoError(t, err)
	terms, err = offer.Select()
	require.NoError(t, err)
	limits.PSPMaximumMinor = 100000
	_, err = Ordinary(terms, 3, limits)
	require.EqualError(t, err, "below_psp_minimum")
}

func TestTariffIncludedDevicesAreFrozenAndPriceOnlyAdditionalDevices(t *testing.T) {
	policy, err := catalog.NewPolicy(catalog.ServerPolicy{ID: "30000000-0000-4000-8000-000000000011", Revision: 1, IncludedDevices: 3, SquadUUIDs: []string{"40000000-0000-4000-8000-000000000011"}})
	require.NoError(t, err)
	offer, err := catalog.NewOffer(policy, catalog.ServerOffer{ID: "50000000-0000-4000-8000-000000000011", PolicyID: policy.Snapshot().ID, Revision: 2, DurationDays: 30, BaseMinor: 19900, SeatRateMinor: 5000, RateBasisSeconds: 30 * 86400, PSPMinimumMinor: 100, IncludedDevices: 5, Currency: "RUB", SaleState: "available", Rounding: "half_up"})
	require.NoError(t, err)
	terms, err := offer.Select()
	require.NoError(t, err)
	limits := Limits{DeviceMaximumKnown: true, PSPMaximumKnown: true, DeviceMaximum: 10, PSPMaximumMinor: 100000, DeviceEvidenceRef: "fixture", PSPEvidenceRef: "fixture"}
	base, err := Ordinary(terms, 5, limits)
	require.NoError(t, err)
	require.EqualValues(t, 19900, base.Snapshot().AmountMinor)
	extra, err := Ordinary(terms, 6, limits)
	require.NoError(t, err)
	require.EqualValues(t, 24900, extra.Snapshot().AmountMinor)
	require.EqualValues(t, 5, extra.Snapshot().Terms.IncludedDevices)
	restored, err := Restore(extra.Bytes(), extra.Hash())
	require.NoError(t, err)
	require.Equal(t, extra.Hash(), restored.Hash())
}
func mustPolicy(t *testing.T, s catalog.ServerPolicy) catalog.Policy {
	t.Helper()
	p, err := catalog.NewPolicy(s)
	require.NoError(t, err)
	return p
}
func TestDraftSnapshotDetachedAndEqualAmountDifferentTerms(t *testing.T) {
	a, limits := quoteFixture(t, 1, "half_up")
	b, _ := quoteFixture(t, 2, "half_up")
	// Included three-seat base price is the same, duration terms differ.
	first, err := Ordinary(a, 3, limits)
	require.NoError(t, err)
	second, err := Ordinary(b, 3, limits)
	require.NoError(t, err)
	require.Equal(t, first.Snapshot().AmountMinor, second.Snapshot().AmountMinor)
	require.NotEqual(t, first.Hash(), second.Hash())
	s := first.Snapshot()
	s.Terms.Policy.SquadUUIDs[0] = "40000000-0000-4000-8000-000000000099"
	restored, err := Restore(first.Bytes(), first.Hash())
	require.NoError(t, err)
	require.Equal(t, first.Hash(), restored.Hash())
	raw, err := VerifyRecoverySnapshot("ordinary_period", 1, first.Bytes(), first.Hash(), 1, first.Snapshot().AmountMinor, "RUB")
	require.NoError(t, err)
	require.JSONEq(t, string(first.Bytes()), string(raw))
	for _, kind := range []string{"device_extension", "bypass_pack", "unknown"} {
		_, err = VerifyRecoverySnapshot(kind, 1, first.Bytes(), first.Hash(), 1, first.Snapshot().AmountMinor, "RUB")
		require.Error(t, err, "unimplemented producer stays closed")
	}
}
func TestDraftRestoreRejectsMutatedTermsAndAmount(t *testing.T) {
	terms, limits := quoteFixture(t, 1, "half_up")
	q, err := Ordinary(terms, 4, limits)
	require.NoError(t, err)
	mutations := map[string]func(*Snapshot){"amount": func(v *Snapshot) { v.AmountMinor++ }, "rounding": func(v *Snapshot) { v.Rounding = "floor" }, "devices": func(v *Snapshot) { v.Devices++ }, "version": func(v *Snapshot) { v.QuoteVersion++ }, "units": func(v *Snapshot) { v.Units++ }, "currency": func(v *Snapshot) { v.Currency = "USD" }, "capability": func(v *Snapshot) { v.DeviceEvidenceRef = "" }}
	for name, change := range mutations {
		t.Run(name, func(t *testing.T) {
			s := q.Snapshot()
			change(&s)
			raw, e := json.Marshal(s)
			require.NoError(t, e)
			_, e = Restore(raw, q.Hash())
			require.Error(t, e)
		})
	}
	_, err = Restore(append(q.Bytes(), []byte(` {}`)...), q.Hash())
	require.Error(t, err)
}
