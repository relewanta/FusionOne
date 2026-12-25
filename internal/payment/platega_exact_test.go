package payment

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/contracts/integration"
)

const exactFixtureMerchant = "90000000-0000-4000-8000-000000000001"
const exactFixtureTx = "90000000-0000-4000-8000-000000000002"

func exactFixtureContext() ExactContext {
	return ExactContext{OrderID: "60000000-0000-4000-8000-000000000001", OwnerID: "70000000-0000-4000-8000-000000000001", AttemptID: "80000000-0000-4000-8000-000000000001", SnapshotHash: strings.Repeat("a", 64), AmountMinor: 204, Currency: "RUB", AccountRevision: 1, ValidUntil: time.Date(2028, 3, 1, 0, 0, 0, 0, time.UTC)}
}
func exactFixtureConfig(endpoint string) ExactConfig {
	return ExactConfig{Endpoint: endpoint, MerchantID: exactFixtureMerchant, Secret: "synthetic-merchant-secret-only", Fixture: true, Capabilities: integration.MerchantCapabilities{Provider: "platega", Merchant: exactFixtureMerchant, Currency: "RUB", MinimumMinor: integration.IntCapability{Known: true, Value: 1}, MaximumMinor: integration.IntCapability{Known: true, Value: 100000}, ReferenceMaxBytes: integration.IntCapability{Known: true, Value: 2048}, RegistryRecovery: true, Scope: "synthetic"}, CurrentPayloadKey: "fixture_v1", PayloadKeys: map[string][]byte{"fixture_v1": bytes.Repeat([]byte{7}, 32)}, Timeout: 2 * time.Second}
}

func TestPlategaCustomerMetadataUsesServerIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, email string
		resolverErr bool
		wantCalls   int32
	}{
		{"verified_email", "buyer@example.test", false, 1},
		{"telegram_id", "123456789@telegram.org", false, 1},
		{"display_name", "Buyer <buyer@example.test>", false, 0},
		{"invalid", "not-an-email", false, 0},
		{"missing", "", false, 0},
		{"resolver_failure", "buyer@example.test", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var body struct {
					Metadata struct {
						UserID    string `json:"userId"`
						UserEmail string `json:"user_email"`
					} `json:"metadata"`
				}
				require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				require.Equal(t, exactFixtureContext().OwnerID, body.Metadata.UserID)
				require.Equal(t, tc.email, body.Metadata.UserEmail)
				w.WriteHeader(http.StatusBadRequest)
			}))
			defer server.Close()
			cfg := exactFixtureConfig(server.URL)
			cfg.CustomerEmail = func(_ context.Context, owner string) (string, error) {
				require.Equal(t, exactFixtureContext().OwnerID, owner)
				if tc.resolverErr {
					return "", errors.New("private resolver error")
				}
				return tc.email, nil
			}
			p, err := NewExactPlatega(cfg)
			require.NoError(t, err)
			_, err = p.Create(t.Context(), exactFixtureContext(), func(string, string, time.Time) error { t.Fatal("no invoice expected"); return nil })
			require.Error(t, err)
			require.Equal(t, tc.wantCalls, calls.Load())
		})
	}
}

func TestPlategaLiveReadOnlyCannotCreateInvoice(t *testing.T) {
	cfg := exactFixtureConfig("https://api.payplatform.cc")
	cfg.Fixture = false
	cfg.LiveReadOnlyAuthorized = true
	p, err := NewExactPlatega(cfg)
	require.NoError(t, err)
	require.NoError(t, p.readyLookup(exactFixtureContext()))
	require.ErrorIs(t, p.Ready(exactFixtureContext()), ErrLiveFinancialDisabled)
	_, err = p.Create(t.Context(), exactFixtureContext(), func(string, string, time.Time) error { t.Fatal("read-only must not create"); return nil })
	require.ErrorIs(t, err, ErrLiveFinancialDisabled)
	cfg.LiveReadOnlyAuthorized = false
	p, err = NewExactPlatega(cfg)
	require.NoError(t, err)
	require.ErrorIs(t, p.readyLookup(exactFixtureContext()), ErrLiveFinancialDisabled)
}

func TestPlategaOneRubleTestAuthorization(t *testing.T) {
	e := exactFixtureContext()
	e.AmountMinor = 100
	e.ValidUntil = time.Now().UTC().Add(time.Minute)
	var consumed atomic.Int32
	a, err := NewTestInvoiceAuthorization(e, func(_ context.Context, got ExactContext) error {
		require.Equal(t, e, got)
		consumed.Add(1)
		return nil
	})
	require.NoError(t, err)
	cfg := exactFixtureConfig("https://api.payplatform.cc")
	cfg.Fixture = false
	cfg.LiveReadOnlyAuthorized = true
	cfg.TestInvoice = a
	cfg.CustomerEmail = func(context.Context, string) (string, error) { return "buyer@example.test", nil }
	p, err := NewExactPlatega(cfg)
	require.NoError(t, err)
	var sent atomic.Int32
	p.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		sent.Add(1)
		return nil, errors.New("simulated lost response")
	})
	wrong := e
	wrong.OwnerID = "70000000-0000-4000-8000-000000000002"
	require.ErrorIs(t, p.Ready(wrong), ErrLiveFinancialDisabled)
	wrong = e
	wrong.AmountMinor++
	require.ErrorIs(t, p.Ready(wrong), ErrLiveFinancialDisabled)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = p.Create(context.Background(), e, func(string, string, time.Time) error { return nil })
		}()
	}
	wg.Wait()
	require.EqualValues(t, 1, consumed.Load())
	require.EqualValues(t, 1, sent.Load())
}

func TestLostCreateResponseIsScopedToOneTestInvoice(t *testing.T) {
	e := exactFixtureContext()
	e.AmountMinor = 100
	e.ValidUntil = time.Now().UTC().Add(time.Minute)
	cfg := exactFixtureConfig("https://api.payplatform.cc")
	cfg.Fixture = false
	cfg.LiveReadOnlyAuthorized = true
	cfg.TestLostCreateResponse = true
	_, err := NewExactPlatega(cfg)
	require.ErrorIs(t, err, ErrExactConfig)
	a, err := NewTestInvoiceAuthorization(e, func(context.Context, ExactContext) error { return nil })
	require.NoError(t, err)
	cfg.TestInvoice = a
	cfg.CustomerEmail = func(context.Context, string) (string, error) { return "buyer@example.test", nil }
	p, err := NewExactPlatega(cfg)
	require.NoError(t, err)
	var sent atomic.Int32
	p.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		sent.Add(1)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"transactionId":"90000000-0000-4000-8000-000000000002"}`))}, nil
	})
	_, err = p.Create(t.Context(), e, func(string, string, time.Time) error { t.Fatal("lost response cannot be observed"); return nil })
	require.ErrorIs(t, err, context.DeadlineExceeded)
	_, err = p.Create(t.Context(), e, func(string, string, time.Time) error { return nil })
	require.ErrorIs(t, err, ErrLiveFinancialDisabled)
	require.EqualValues(t, 1, sent.Load())
}

func TestVerifiedRefundCompletionBindsProviderRecord(t *testing.T) {
	completed := time.Date(2026, 11, 13, 20, 6, 25, 523121000, time.UTC)
	base := ExactStatus{verified: true, expected: exactFixtureContext(), refunds: []verifiedRefund{{ID: exactFixtureTx, Status: "Succeeded", Currency: "RUB", Amount: json.RawMessage("1.00"), CompletedAt: &completed}}}
	at, err := base.RefundCompletion(exactFixtureTx, 100, "RUB")
	require.NoError(t, err)
	require.Equal(t, completed, at)
	_, err = base.RefundCompletion(exactFixtureTx, 101, "RUB")
	require.ErrorIs(t, err, ErrExactResponse)
	_, err = base.RefundCompletion(exactFixtureMerchant, 100, "RUB")
	require.ErrorIs(t, err, ErrExactResponse)
	base.refunds = append(base.refunds, base.refunds[0])
	_, err = base.RefundCompletion(exactFixtureTx, 100, "RUB")
	require.ErrorIs(t, err, ErrExactResponse)
	base.refunds = nil
	at, err = base.RefundCompletion(exactFixtureTx, 100, "RUB")
	require.NoError(t, err)
	require.True(t, at.IsZero())
}

func TestRefundCompletionParsedFromVerifiedProviderLookup(t *testing.T) {
	cfg := exactFixtureConfig("http://127.0.0.1:1")
	p, err := NewExactPlatega(cfg)
	require.NoError(t, err)
	e := exactFixtureContext()
	reference, err := p.reference(e)
	require.NoError(t, err)
	completed := time.Date(2026, 11, 13, 20, 6, 25, 523121000, time.UTC)
	body, err := json.Marshal(map[string]any{"id": exactFixtureTx, "status": "CHARGEBACKED", "mechantId": exactFixtureMerchant, "payload": reference, "paymentMethod": "SBPQR", "paymentDetails": map[string]any{"amount": 2.04, "currency": "RUB"}, "refunds": []any{map[string]any{"refundOperationId": exactFixtureMerchant, "status": "Succeeded", "amount": 1.0, "currency": "RUB", "completedAt": completed}}})
	require.NoError(t, err)
	p.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(bytes.NewReader(body))}, nil
	})
	status, err := p.Lookup(t.Context(), e, exactFixtureTx)
	require.NoError(t, err)
	at, err := status.RefundCompletion(exactFixtureMerchant, 100, "RUB")
	require.NoError(t, err)
	require.Equal(t, completed, at)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestR1PlategaExactDecimalAndPayloadBinding(t *testing.T) {
	for value, expected := range map[string]int64{"2.04": 204, "1.0100": 101, "1e2": 10000, "90071992547409.91": 9007199254740991} {
		n, err := exactMinor([]byte(value))
		require.NoError(t, err, value)
		require.Equal(t, expected, n)
		roundtrip, err := exactMinor([]byte(minorJSON(n)))
		require.NoError(t, err)
		require.Equal(t, n, roundtrip)
	}
	for _, value := range []string{"0", "-1", "1.001", "90071992547409.92", `"2.04"`, "1e999999999", "NaN", "2.04 1", "null"} {
		_, err := exactMinor([]byte(value))
		require.Error(t, err, value)
	}
	cfg := exactFixtureConfig("http://127.0.0.1:1")
	client, err := NewExactPlatega(cfg)
	require.NoError(t, err)
	e := exactFixtureContext()
	reference, err := client.reference(e)
	require.NoError(t, err)
	require.True(t, client.verifyReference(reference, e))
	cfg.PayloadKeys["fixture_v1"][0]++
	require.True(t, client.verifyReference(reference, e), "copy server key bytes")
	wrong := e
	wrong.AmountMinor++
	require.False(t, client.verifyReference(reference, wrong))
	wrong = e
	wrong.SnapshotHash = strings.Repeat("b", 64)
	require.False(t, client.verifyReference(reference, wrong))
	wrong = e
	wrong.AccountRevision++
	require.False(t, client.verifyReference(reference, wrong))
	wrong = e
	wrong.ValidUntil = wrong.ValidUntil.Add(time.Second)
	require.False(t, client.verifyReference(reference, wrong))
	rotated := exactFixtureConfig("http://127.0.0.1:1")
	rotated.CurrentPayloadKey = "fixture_v2"
	rotated.PayloadKeys["fixture_v2"] = bytes.Repeat([]byte{8}, 32)
	next, err := NewExactPlatega(rotated)
	require.NoError(t, err)
	require.True(t, next.verifyReference(reference, e), "known old key verifies saved references")
	require.NotContains(t, fmt.Sprintf("%+v %#v", client, cfg), cfg.Secret)
}
func TestR1PlategaHTTPContractAndObservedResponseLoss(t *testing.T) {
	for _, mode := range []string{"success", "lookup_failure", "wrong_amount", "subminor", "wrong_payload", "wrong_merchant", "duplicate_key", "create_rejected_unproven", "create_rejected_proven", "lost_create_response", "unexpected_created_status", "create_timeout"} {
		t.Run(mode, func(t *testing.T) {
			var creates, lookups atomic.Int32
			var mu sync.Mutex
			payload := ""
			var observed atomic.Bool
			e := exactFixtureContext()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-MerchantId") != exactFixtureMerchant || r.Header.Get("X-Secret") != "synthetic-merchant-secret-only" {
					t.Error("header contract mismatch")
					w.WriteHeader(401)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if r.Method == "POST" && r.URL.Path == "/transaction/process" {
					creates.Add(1)
					var request map[string]json.RawMessage
					if json.NewDecoder(r.Body).Decode(&request) != nil {
						t.Error("invalid request")
						w.WriteHeader(400)
						return
					}
					var details struct {
						Amount   json.RawMessage
						Currency string
					}
					_ = json.Unmarshal(request["paymentDetails"], &details)
					if string(details.Amount) != "2.04" || details.Currency != "RUB" || string(request["paymentMethod"]) != "2" || request["id"] != nil {
						t.Error("exact amount/SBP/generated ID contract mismatch")
					}
					var metadata struct{ UserID string }
					_ = json.Unmarshal(request["metadata"], &metadata)
					if metadata.UserID != e.OwnerID {
						t.Error("server payer metadata missing")
					}
					var reference string
					_ = json.Unmarshal(request["payload"], &reference)
					mu.Lock()
					payload = reference
					mu.Unlock()
					if strings.HasPrefix(mode, "create_rejected") {
						w.WriteHeader(400)
						_, _ = w.Write([]byte(`{"statusCode":400,"message":"synthetic rejection"}`))
						return
					}
					if mode == "create_timeout" {
						<-r.Context().Done()
						return
					}
					if mode == "lost_create_response" {
						conn, _, err := w.(http.Hijacker).Hijack()
						if err == nil {
							conn.Close()
						}
						return
					}
					status := "PENDING"
					if mode == "unexpected_created_status" {
						status = "CONFIRMED"
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"transactionId": exactFixtureTx, "merchantId": exactFixtureMerchant, "redirect": "https://pay.example.test/fixture?opaque=synthetic-only#hosted-form", "status": status, "expiresIn": "00:15:00"})
					return
				}
				if r.Method == "GET" && r.URL.Path == "/transaction/"+exactFixtureTx {
					lookups.Add(1)
					if !observed.Load() {
						t.Error("ID observation must precede verification lookup")
					}
					if mode == "lookup_failure" {
						w.WriteHeader(503)
						_, _ = w.Write([]byte(`{"error":"sensitive-provider-text-omitted"}`))
						return
					}
					mu.Lock()
					reference := payload
					mu.Unlock()
					amount := json.Number("2.04")
					merchant := exactFixtureMerchant
					if mode == "wrong_amount" {
						amount = "2.05"
					}
					if mode == "subminor" {
						amount = "2.041"
					}
					if mode == "wrong_payload" {
						reference += "tampered"
					}
					if mode == "wrong_merchant" {
						merchant = "90000000-0000-4000-8000-000000000099"
					}
					response := map[string]any{"id": exactFixtureTx, "status": "PENDING", "mechantId": merchant, "payload": reference, "paymentMethod": "SBPQR", "paymentDetails": map[string]any{"amount": amount, "currency": "RUB"}}
					if mode == "duplicate_key" {
						raw, _ := json.Marshal(response)
						raw = append([]byte(`{"PAYLOAD":"ambiguous",`), raw[1:]...)
						_, _ = w.Write(raw)
						return
					}
					_ = json.NewEncoder(w).Encode(response)
					return
				}
				w.WriteHeader(404)
			}))
			defer server.Close()
			cfg := exactFixtureConfig(server.URL)
			if mode == "create_timeout" {
				cfg.Timeout = 50 * time.Millisecond
			}
			if mode == "create_rejected_proven" {
				cfg.Definitive400EvidenceRef = "fixture_verified_400_no_side_effect"
			}
			client, err := NewExactPlatega(cfg)
			require.NoError(t, err)
			started := time.Now()
			invoice, err := client.Create(context.Background(), e, func(transaction, url string, expiresAt time.Time) error {
				require.Equal(t, exactFixtureTx, transaction)
				require.Contains(t, url, "#hosted-form")
				require.WithinDuration(t, started.Add(15*time.Minute), expiresAt, time.Second)
				observed.Store(true)
				return nil
			})
			require.Equal(t, int32(1), creates.Load(), "no automatic create retry")
			if mode == "success" {
				require.NoError(t, err)
				require.Equal(t, int64(204), invoice.AmountMinor)
				require.Contains(t, invoice.PayURL, "#hosted-form")
				require.WithinDuration(t, started.Add(15*time.Minute), invoice.ExpiresAt, time.Second)
				client.cfg.Capabilities.MinimumMinor.Value = 10000
				historical, readErr := client.Lookup(context.Background(), e, exactFixtureTx)
				require.NoError(t, readErr, "historical transaction read ignores current quote minimum")
				require.Equal(t, "PENDING", historical.State())
			} else {
				require.Error(t, err)
				require.Empty(t, invoice.PayURL)
				require.NotContains(t, err.Error(), "sensitive-provider-text-omitted")
			}
			var typed *ExactProviderError
			if mode == "create_rejected_proven" {
				require.True(t, errors.As(err, &typed))
				require.True(t, typed.Rejected)
			}
			if mode == "create_rejected_unproven" {
				require.True(t, errors.As(err, &typed))
				require.False(t, typed.Rejected)
			}
			if !strings.HasPrefix(mode, "create_rejected") && mode != "lost_create_response" && mode != "create_timeout" {
				require.True(t, observed.Load(), "known ID survives later failures")
			}
		})
	}
}
func TestR1PlategaLiveGateAndWebhookSecurity(t *testing.T) {
	cfg := exactFixtureConfig("https://api.payplatform.cc")
	cfg.Fixture = false
	cfg.LiveOperationsAuthorized = true
	client, err := NewExactPlatega(cfg)
	require.NoError(t, err)
	_, err = client.Create(context.Background(), exactFixtureContext(), func(string, string, time.Time) error { t.Fatal("no live observation allowed"); return nil })
	require.ErrorIs(t, err, ErrLiveFinancialDisabled)
	for _, endpoint := range []string{"http://api.payplatform.cc", "https://app.platega.io", "https://example.test", "http://localhost:1234"} {
		bad := cfg
		bad.Endpoint = endpoint
		bad.Fixture = true
		_, err = NewExactPlatega(bad)
		require.Error(t, err)
	}
	require.True(t, OfficialPlategaAPIEndpoint("https://api.eu.payplatform.cc"))
	require.False(t, OfficialPlategaAPIEndpoint("https://api.payplatform.cc:443"))
	r := httptest.NewRequest("POST", "https://example.test/callback", nil)
	r.Header.Set("X-MerchantId", cfg.MerchantID)
	r.Header.Set("X-Secret", cfg.Secret)
	require.True(t, client.ValidateWebhook(r))
	r.Header.Add("X-Secret", "other")
	require.False(t, client.ValidateWebhook(r))
	r.Header.Del("X-Secret")
	require.False(t, client.ValidateWebhook(r))
	var forwarded atomic.Int32
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { forwarded.Add(1); w.WriteHeader(500) }))
	defer foreign.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, foreign.URL, http.StatusTemporaryRedirect)
	}))
	defer origin.Close()
	fixtureClient, err := NewExactPlatega(exactFixtureConfig(origin.URL))
	require.NoError(t, err)
	_, err = fixtureClient.Create(context.Background(), exactFixtureContext(), func(string, string, time.Time) error { t.Error("redirect must not produce an observation"); return nil })
	require.Error(t, err)
	require.Zero(t, forwarded.Load(), "credentials never forwarded to another host")
	var zero ExactStatus
	_, err = zero.Invoice("https://pay.example.test/fixture")
	require.Error(t, err)
}

func TestR1PlategaOwnerAmountBoundsAndMissingIDNoRequest(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(503) }))
	defer server.Close()
	cfg := exactFixtureConfig(server.URL)
	cfg.Capabilities.MinimumMinor.Value = 100
	cfg.Capabilities.MaximumMinor.Value = 100000000
	cfg.Capabilities.RegistryRecovery = false
	cfg.Capabilities.ManualReviewMissingID = true
	p, err := NewExactPlatega(cfg)
	require.NoError(t, err)
	for _, amount := range []int64{99, 100, 100000000, 100000001} {
		before := calls.Load()
		e := exactFixtureContext()
		e.AmountMinor = amount
		_, err = p.Create(t.Context(), e, func(string, string, time.Time) error { return nil })
		require.Error(t, err, "fixture503 or rejected amount; no real charge")
		if amount == 100 || amount == 100000000 {
			require.Equal(t, before+1, calls.Load())
		} else {
			require.Equal(t, before, calls.Load())
		}
	}
	before := calls.Load()
	_, err = p.Lookup(t.Context(), exactFixtureContext(), "")
	require.Error(t, err)
	require.Equal(t, before, calls.Load(), "missing ID never causes guessed search")
}

func TestLivePlategaCreateRequiresEvidenceAndDoesNotRetryLostResponse(t *testing.T) {
	cfg := exactFixtureConfig("https://api.payplatform.cc")
	cfg.Fixture = false
	cfg.LiveOperationsAuthorized = true
	cfg.LiveReadOnlyAuthorized = true
	cfg.Capabilities.Scope = "live_t004_t072"
	cfg.Capabilities.MinimumMinor.Value = 100
	cfg.Capabilities.MaximumMinor.Value = 100000000
	cfg.Capabilities.ManualReviewMissingID = true
	var emailLookups atomic.Int32
	cfg.CustomerEmail = func(context.Context, string) (string, error) { emailLookups.Add(1); return "buyer@example.test", nil }
	client, err := NewExactPlatega(cfg)
	require.NoError(t, err)
	var calls atomic.Int32
	client.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) { calls.Add(1); return nil, context.DeadlineExceeded })
	require.NoError(t, client.Ready(exactFixtureContext()))
	email, err := client.ReadyCustomer(t.Context(), exactFixtureContext())
	require.NoError(t, err)
	_, err = client.CreateWithCustomer(t.Context(), exactFixtureContext(), email, func(string, string, time.Time) error { t.Fatal("no response to observe"); return nil })
	require.Error(t, err)
	require.EqualValues(t, 1, calls.Load())
	require.EqualValues(t, 1, emailLookups.Load(), "dispatch reuses validated preflight data")
	cfg.Capabilities.RegistryRecovery = false
	denied, err := NewExactPlatega(cfg)
	require.NoError(t, err)
	require.ErrorIs(t, denied.Ready(exactFixtureContext()), ErrLiveFinancialDisabled)
}
