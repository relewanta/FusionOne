package orderdraft

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/billing"
)

func bypassPackageFixture() BypassPackage {
	return BypassPackage{ID: "10000000-0000-0000-0000-000000000090", Revision: 1, Bytes: 10_000_000_000, PriceMinor: 101, Currency: "RUB", Rounding: "half_up", PSPMinimumMinor: 1, SquadUUIDs: []string{"10000000-0000-0000-0000-000000000091"}}
}
func TestBypassQuoteExactFrozenDetachedAndRecovery(t *testing.T) {
	p := bypassPackageFixture()
	limits := Limits{PSPMaximumKnown: true, PSPMaximumMinor: 1000, PSPEvidenceRef: "synthetic-only-no-merchant-proof"}
	q, err := BypassFromServer(p, limits)
	require.NoError(t, err)
	require.EqualValues(t, 101, q.Snapshot().AmountMinor)
	require.NotContains(t, string(q.Bytes()), "devices")
	require.NotContains(t, string(q.Bytes()), "duration")
	copy := q.Snapshot()
	copy.Bypass.Bytes = 1
	copy.Bypass.SquadUUIDs[0] = "bad"
	p.PriceMinor = 999
	p.SquadUUIDs[0] = "bad"
	require.EqualValues(t, 10_000_000_000, q.Snapshot().Bypass.Bytes)
	restored, err := Restore(q.Bytes(), q.Hash())
	require.NoError(t, err)
	require.Equal(t, q.Hash(), restored.Hash())
	raw, err := VerifyRecoverySnapshot("bypass_pack", 1, q.Bytes(), q.Hash(), 1, 101, "RUB")
	require.NoError(t, err)
	require.JSONEq(t, string(q.Bytes()), string(raw))
	_, err = VerifyRecoverySnapshot("bypass_pack", 1, q.Bytes(), q.Hash(), 10_000_000_000, 101, "RUB")
	require.Error(t, err, "bytes cannot replace order units")
	var injected map[string]any
	require.NoError(t, json.Unmarshal(q.Bytes(), &injected))
	injected["devices"] = 3
	raw, err = json.Marshal(injected)
	require.NoError(t, err)
	_, err = Restore(raw, q.Hash())
	require.Error(t, err)
}
func TestBypassQuoteMissingPolicyMinCapAndBadBytes(t *testing.T) {
	limits := Limits{PSPMaximumKnown: true, PSPMaximumMinor: 1000, PSPEvidenceRef: "synthetic-only"}
	for _, test := range []struct {
		name     string
		change   func(*BypassPackage)
		expected error
	}{
		{"policy", func(p *BypassPackage) { p.Rounding = "" }, billing.PolicyRequired},
		{"psp_min", func(p *BypassPackage) { p.PSPMinimumMinor = 102 }, billing.Code("below_psp_minimum")},
		{"psp_max", func(p *BypassPackage) { p.PriceMinor = 1001 }, billing.Code("above_psp_maximum")},
		{"negative_bytes", func(p *BypassPackage) { p.Bytes = -1 }, ErrInvalid},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := bypassPackageFixture()
			test.change(&p)
			_, err := BypassFromServer(p, limits)
			require.ErrorIs(t, err, test.expected)
		})
	}
}
