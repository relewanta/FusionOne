package payment

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestR1PlategaExportRecoveryWithoutMetadataOrExpiry(t *testing.T) {
	for _, mode := range []string{"pending", "confirmed", "absent", "tampered", "metadata_only", "duplicate", "invalid_id", "oversize", "duplicate_key", "wrong_amount", "wrong_merchant", "wrong_lookup_payload"} {
		t.Run(mode, func(t *testing.T) {
			e := exactFixtureContext()
			var reference string
			var gets atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gets.Add(1)
				require.Equal(t, http.MethodGet, r.Method)
				require.Equal(t, "/transaction/"+exactFixtureTx, r.URL.Path)
				require.Equal(t, exactFixtureMerchant, r.Header.Get("X-MerchantId"))
				require.Equal(t, "synthetic-merchant-secret-only", r.Header.Get("X-Secret"))
				state, amount, merchant, payload := "PENDING", "2.04", exactFixtureMerchant, reference
				if mode == "confirmed" {
					state = "CONFIRMED"
				}
				if mode == "wrong_amount" {
					amount = "2.03"
				}
				if mode == "wrong_merchant" {
					merchant = exactFixtureTx
				}
				if mode == "wrong_lookup_payload" {
					payload += "x"
				}
				w.Header().Set("Content-Type", "application/json")
				// No metadata, paidAt or expiresIn; fee is not the collected amount.
				_ = json.NewEncoder(w).Encode(map[string]any{"id": exactFixtureTx, "mechantId": merchant, "payload": payload, "status": state, "paymentMethod": "SBPQR", "paymentDetails": map[string]any{"amount": json.Number(amount), "currency": "RUB"}, "comission": json.Number("0.07")})
			}))
			defer server.Close()
			client, err := NewExactPlatega(exactFixtureConfig(server.URL))
			require.NoError(t, err)
			reference, err = client.reference(e)
			require.NoError(t, err)
			require.LessOrEqual(t, len(reference), PlategaPayloadMaxBytes)
			row := map[string]any{"recordId": exactFixtureTx, "payload": reference}
			rows := []map[string]any{row}
			switch mode {
			case "absent":
				rows = nil
			case "tampered":
				row["payload"] = reference + "x"
			case "metadata_only":
				delete(row, "payload")
				row["metadata"] = map[string]string{"orderId": e.OrderID, "payload": reference}
			case "duplicate":
				rows = append(rows, row)
			case "invalid_id":
				row["recordId"] = "../other"
			}
			raw, err := json.Marshal(rows)
			require.NoError(t, err)
			if mode == "oversize" {
				raw = []byte(strings.Repeat(" ", PlategaExportMaxBytes+1))
			}
			if mode == "duplicate_key" {
				raw = []byte(`[{"recordId":"` + exactFixtureTx + `","RECORDID":"` + exactFixtureMerchant + `","payload":"` + reference + `"}]`)
			}
			status, err := client.LookupExport(context.Background(), e, raw)
			if mode == "pending" || mode == "confirmed" {
				require.NoError(t, err)
				expectedState := "PENDING"
				if mode == "confirmed" {
					expectedState = "CONFIRMED"
				}
				require.Equal(t, expectedState, status.State())
				_, _, tx, err := status.Values()
				require.NoError(t, err)
				require.Equal(t, exactFixtureTx, tx)
			} else {
				require.ErrorIs(t, err, ErrExactResponse)
				require.Equal(t, "unverified", status.State())
			}
			if strings.HasPrefix(mode, "wrong_") || mode == "pending" || mode == "confirmed" {
				require.EqualValues(t, 1, gets.Load())
			} else {
				require.Zero(t, gets.Load(), "bad export must fail before network")
			}
		})
	}
}

func TestR1PlategaApplicationPayloadLimit(t *testing.T) {
	client, err := NewExactPlatega(exactFixtureConfig("http://127.0.0.1:1"))
	require.NoError(t, err)
	e := exactFixtureContext()
	for _, size := range []int{PlategaPayloadMaxBytes, PlategaPayloadMaxBytes + 1} {
		payload := "p1." + strings.Repeat("a", size-68) + "." + strings.Repeat("0", 64)
		require.Len(t, payload, size)
		require.False(t, client.verifyReference(payload, e))
		_, err := client.InspectReference(payload)
		require.Error(t, err)
	}
}
