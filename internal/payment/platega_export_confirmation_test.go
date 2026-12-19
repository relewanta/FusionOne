package payment

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestExportConfirmationCandidateRequiresBoundCompleteUTCRow(t *testing.T) {
	for _, mode := range []string{"valid", "from_boundary", "to_boundary", "missing", "null", "duplicate", "wrong_id", "wrong_payload", "wrong_status", "malformed", "outside", "duplicate_key"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			var reference string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				require.Equal(t, "POST", r.Method)
				require.Equal(t, "/transaction/export/json", r.URL.Path)
				var q struct {
					TimeZoneID string `json:"timeZoneId"`
				}
				require.NoError(t, json.NewDecoder(r.Body).Decode(&q))
				require.Equal(t, "UTC", q.TimeZoneID)
				w.Header().Set("Content-Type", "application/json")
				row := map[string]any{"recordId": exactFixtureTx, "payload": reference, "status": "CONFIRMED", "confirmedAt": "2028-02-29 12:30:00"}
				switch mode {
				case "from_boundary":
					row["confirmedAt"] = "2028-02-29 00:00:00"
				case "to_boundary":
					row["confirmedAt"] = "2028-03-01 00:00:00"
				case "missing":
					delete(row, "confirmedAt")
				case "null":
					row["confirmedAt"] = nil
				case "wrong_id":
					row["recordId"] = exactFixtureMerchant
				case "wrong_payload":
					row["payload"] = "untrusted"
				case "wrong_status":
					row["status"] = "PENDING"
				case "malformed":
					row["confirmedAt"] = "2028-02-30 12:30:00"
				case "outside":
					row["confirmedAt"] = "2028-03-02 00:00:00"
				case "duplicate_key":
					_, _ = w.Write([]byte(`[{"recordId":"` + exactFixtureTx + `","RECORDID":"` + exactFixtureTx + `"}]`))
					return
				}
				rows := []map[string]any{row}
				if mode == "duplicate" {
					rows = append(rows, row)
				}
				_ = json.NewEncoder(w).Encode(rows)
			}))
			defer server.Close()
			p, err := NewExactPlatega(exactFixtureConfig(server.URL))
			require.NoError(t, err)
			e := exactFixtureContext()
			reference, err = p.reference(e)
			require.NoError(t, err)
			status := ExactStatus{producer: p, verified: true, state: "CONFIRMED", transaction: exactFixtureTx, expected: e, merchant: exactFixtureMerchant}
			from := time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC)
			to := from.Add(24 * time.Hour)
			candidate, err := p.FetchExportConfirmationCandidate(context.Background(), status, from, to)
			if mode == "valid" || mode == "from_boundary" || mode == "to_boundary" {
				require.NoError(t, err)
				if mode == "valid" {
					require.True(t, candidate.Time.Equal(time.Date(2028, 2, 29, 12, 30, 0, 0, time.UTC)))
				}
				if mode == "from_boundary" {
					require.True(t, candidate.Time.Equal(from))
				}
				if mode == "to_boundary" {
					require.True(t, candidate.Time.Equal(to))
				}
			} else {
				require.Error(t, err)
				require.True(t, candidate.Time.IsZero())
			}
			require.EqualValues(t, 1, calls.Load())
			_, err = p.FetchExportConfirmationCandidate(context.Background(), status, from, from.Add(32*24*time.Hour))
			require.Error(t, err)
			require.EqualValues(t, 1, calls.Load())
		})
	}
}

func TestTestInvoiceNoSendProofRequiresCompleteNonmatchingExport(t *testing.T) {
	for _, mode := range []string{"no_match", "matching_payload", "malformed_row", "invalid_json"} {
		t.Run(mode, func(t *testing.T) {
			e := exactFixtureContext()
			var reference string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, "POST", r.Method)
				require.Equal(t, "/transaction/export/json", r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				if mode == "invalid_json" {
					_, _ = w.Write([]byte(`{}`))
					return
				}
				payload := "p1.other.signature"
				if mode == "matching_payload" {
					payload = reference
				}
				if mode == "malformed_row" {
					_, _ = w.Write([]byte(`[{"recordId":"bad","payload":"` + payload + `"}]`))
					return
				}
				_ = json.NewEncoder(w).Encode([]map[string]string{{"recordId": exactFixtureTx, "payload": payload}})
			}))
			defer server.Close()
			p, err := NewExactPlatega(exactFixtureConfig(server.URL))
			require.NoError(t, err)
			reference, err = p.reference(e)
			require.NoError(t, err)
			from := time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC)
			proof, err := p.VerifyTestInvoiceNotSent(context.Background(), e, from, from.Add(24*time.Hour))
			if mode == "no_match" {
				require.NoError(t, err)
				require.True(t, proof.Matches(e))
				proofFrom, proofTo, rows := proof.Window()
				require.Equal(t, from, proofFrom)
				require.Equal(t, from.Add(24*time.Hour), proofTo)
				require.Equal(t, 1, rows)
			} else {
				require.Error(t, err)
				require.False(t, proof.Matches(e))
			}
		})
	}
}
