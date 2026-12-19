package recovery

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOfflineCreateIntentExactCipherBinding(t *testing.T) {
	key, sealer := keyFixture(t)
	p, err := sealer.Seal(bindingFixture(), []byte(`{"owned":"prepared metadata fixture"}`))
	require.NoError(t, err)
	a := Attempt{ID: "60000000-0000-4000-8000-000000000002", Provider: "platega", Merchant: "fixture-merchant", CreatedAt: time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC)}
	// Construct the production wire shape with the exact prepared receipt.
	payload := intentPayload{Version: 1, OrderID: p.Binding().OrderID, AttemptID: a.ID, Provider: a.Provider, Merchant: a.Merchant, PreparedLogical: p.LogicalHash(), PreparedCipher: p.CipherHash(), CreatedAt: a.CreatedAt}
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	i, err := sealer.Seal(Binding{OrderID: p.Binding().OrderID, AttemptID: a.ID, Stage: "create_intent"}, raw)
	require.NoError(t, err)
	plain, err := OpenUnverified(key, i)
	require.NoError(t, err)
	got, err := DecodeCreateIntentUnverified(p, i, plain)
	require.NoError(t, err)
	require.Equal(t, a, got)
	reencrypted, err := sealer.Seal(bindingFixture(), []byte(`{"owned":"prepared metadata fixture"}`))
	require.NoError(t, err)
	_, err = DecodeCreateIntentUnverified(reencrypted, i, plain)
	require.Error(t, err, "same logical plaintext must not substitute another ciphertext")
	for _, mutate := range []func(*intentPayload){
		func(v *intentPayload) { v.AttemptID = p.Binding().OrderID },
		func(v *intentPayload) { v.OrderID = a.ID },
		func(v *intentPayload) { v.Version = 2 },
		func(v *intentPayload) { v.CreatedAt = time.Time{} },
		func(v *intentPayload) { v.Provider = "" },
	} {
		v := payload
		mutate(&v)
		raw, err = json.Marshal(v)
		require.NoError(t, err)
		_, err = DecodeCreateIntentUnverified(p, i, raw)
		require.Error(t, err)
	}
	_, err = DecodeCreateIntentUnverified(p, i, append(plain, []byte(`{}`)...))
	require.Error(t, err)
	_, err = DecodeCreateIntentUnverified(p, p, plain)
	require.Error(t, err)
}
