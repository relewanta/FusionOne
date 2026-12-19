package orderdraft

import (
	"encoding/json"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestDiscountFrozenQuoteOwnerGrantAndNoAlias(t *testing.T) {
	terms, limits := quoteFixture(t, 1, "half_up")
	basis := DiscountBasis{GrantRef: "10000000-0000-4000-8000-000000000001", OwnerID: "10000000-0000-4000-8000-000000000002", Percent: 50}
	q, err := DiscountedOrdinary(terms, 4, limits, basis)
	require.NoError(t, err)
	require.EqualValues(t, 76, q.Snapshot().AmountMinor)
	oldHash := q.Hash()
	view := q.Snapshot()
	view.Discount.Percent = 99
	require.Equal(t, oldHash, q.Hash())
	restored, err := Restore(q.Bytes(), q.Hash())
	require.NoError(t, err)
	require.Equal(t, q.Hash(), restored.Hash())
	var wire map[string]any
	require.NoError(t, json.Unmarshal(q.Bytes(), &wire))
	wire["discount"].(map[string]any)["percent"] = 51
	raw, err := json.Marshal(wire)
	require.NoError(t, err)
	_, err = Restore(raw, q.Hash())
	require.Error(t, err)
	ordinary, err := Ordinary(terms, 4, limits)
	require.NoError(t, err)
	require.NotContains(t, string(ordinary.Bytes()), "discount")
}
