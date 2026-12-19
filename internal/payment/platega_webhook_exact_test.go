package payment

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestR1PlategaAllCallbackStatusesAndExactRefundTotals(t *testing.T) {
	client, err := NewExactPlatega(exactFixtureConfig("http://127.0.0.1:1"))
	require.NoError(t, err)
	for _, status := range []string{"CONFIRMED", "CANCELED", "CHARGEBACKED", "PARTIALLY_REFUNDED", "DISPUTED"} {
		for _, secret := range []string{"synthetic-merchant-secret-only", "forged"} {
			raw, _ := json.Marshal(map[string]any{"id": exactFixtureTx, "status": status, "amount": json.Number("2.04"), "currency": "RUB", "refundedAmount": json.Number("0.50"), "refundableAmount": json.Number("0.00")})
			r := httptest.NewRequest("POST", "https://fixture.invalid/callback", bytes.NewReader(raw))
			r.Header.Set("Content-Type", "application/json; charset=utf-8")
			r.Header.Set("X-MerchantId", exactFixtureMerchant)
			r.Header.Set("X-Secret", secret)
			e, err := client.DecodeWebhook(r)
			if secret == "forged" {
				require.Error(t, err)
				continue
			}
			require.NoError(t, err)
			o, err := e.Values()
			require.NoError(t, err)
			require.Equal(t, status, o.Status)
			require.EqualValues(t, 50, *o.RefundedAmountMinor)
			require.EqualValues(t, 0, *o.RefundableAmountMinor)
		}
	}
	for _, raw := range []string{"-0.01", "0.001", "1e99999", "\"0\""} {
		_, err := exactAmount(json.RawMessage(raw), true)
		require.Error(t, err)
	}
}

func TestR1PlategaAuthenticatedWebhookBoundary(t *testing.T) {
	client, err := NewExactPlatega(exactFixtureConfig("http://127.0.0.1:1"))
	require.NoError(t, err)
	valid := []byte(`{"id":"90000000-0000-4000-8000-000000000002","status":"CONFIRMED","amount":2.04,"currency":"RUB","paymentMethod":2}`)
	for _, mode := range []string{"valid", "bad_secret", "duplicate_auth", "wrong_currency", "fractional_minor", "duplicate_key", "other_method", "large", "wrong_verb"} {
		t.Run(mode, func(t *testing.T) {
			raw := valid
			if mode == "wrong_currency" {
				raw = bytes.Replace(raw, []byte(`"RUB"`), []byte(`"USD"`), 1)
			}
			if mode == "fractional_minor" {
				raw = bytes.Replace(raw, []byte("2.04"), []byte("2.041"), 1)
			}
			if mode == "duplicate_key" {
				raw = append([]byte(`{"AMOUNT":999,`), raw[1:]...)
			}
			if mode == "other_method" {
				raw = bytes.Replace(raw, []byte(`"paymentMethod":2`), []byte(`"paymentMethod":11`), 1)
			}
			if mode == "large" {
				raw = bytes.Repeat([]byte(" "), 65537)
			}
			req := httptest.NewRequest("POST", "https://fusion.example.test/callback", bytes.NewReader(raw))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-MerchantId", exactFixtureMerchant)
			req.Header.Set("X-Secret", "synthetic-merchant-secret-only")
			if mode == "bad_secret" {
				req.Header.Set("X-Secret", "forged")
			}
			if mode == "duplicate_auth" {
				req.Header.Add("X-MerchantId", exactFixtureMerchant)
			}
			if mode == "wrong_verb" {
				req.Method = "GET"
			}
			proof, err := client.DecodeWebhook(req)
			if mode == "valid" {
				require.NoError(t, err)
				value, err := proof.Values()
				require.NoError(t, err)
				require.Equal(t, int64(204), value.AmountMinor)
				require.Equal(t, "platega", value.Provider)
				require.Nil(t, value.PaidAt, "callback lacks authoritative timestamp")
			} else {
				require.Error(t, err)
			}
		})
	}
	var zero AuthenticatedWebhook
	_, err = zero.Values()
	require.Error(t, err)
	reference, err := client.reference(exactFixtureContext())
	require.NoError(t, err)
	inspected, err := client.InspectReference(reference)
	require.NoError(t, err)
	require.Equal(t, exactFixtureContext(), inspected)
	_, err = client.InspectReference(reference + "tampered")
	require.Error(t, err)
	raw, err := json.Marshal(inspected)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "synthetic-merchant-secret-only")
}

func TestPlategaRefundWebhookPreservesObservationWithoutConfirmation(t *testing.T) {
	client, err := NewExactPlatega(exactFixtureConfig("http://127.0.0.1:1"))
	require.NoError(t, err)
	for _, tc := range []struct {
		name, extra string
		valid       bool
	}{
		{"complete", `,"refundId":"90000000-0000-4000-8000-000000000001","refundAmount":2.04,"refundStatus":"Succeeded"`, true},
		{"provider_refund_without_details", "", true},
		{"partial_evidence", `,"refundStatus":"Succeeded"`, true},
		{"over_original_kept_for_resolution", `,"refundAmount":2.05`, true},
		{"bad_reference", `,"refundId":"invalid"`, false},
		{"fractional_amount", `,"refundAmount":0.001`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"id":"90000000-0000-4000-8000-000000000002","status":"CHARGEBACKED","amount":2.04,"currency":"RUB","paymentMethod":2` + tc.extra + `}`
			r := httptest.NewRequest("POST", "https://fusion.example.test/callback", bytes.NewBufferString(raw))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-MerchantId", exactFixtureMerchant)
			r.Header.Set("X-Secret", "synthetic-merchant-secret-only")
			proof, err := client.DecodeWebhook(r)
			if !tc.valid {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			observation, err := proof.Values()
			require.NoError(t, err)
			require.Equal(t, "CHARGEBACKED", observation.Status)
			if tc.name == "complete" {
				require.Equal(t, exactFixtureMerchant, observation.RefundID)
				require.Equal(t, "Succeeded", observation.RefundStatus)
				require.NotNil(t, observation.RefundAmountMinor)
				require.EqualValues(t, 204, *observation.RefundAmountMinor)
			}
			if tc.name == "over_original_kept_for_resolution" {
				require.EqualValues(t, 205, *observation.RefundAmountMinor)
			}
			require.Nil(t, observation.PaidAt)
		})
	}
}
