package v1candidate

import (
	"bytes"
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/contracts/integration"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/payment"
)

// Measures verified local-simulator payment through the real paid-application
// worker to account_entitlement_projection. It does not claim remote Panel ACK.
func TestG10PaidToAppliedEntitlementLatency100SimulatorPayments(t *testing.T) {
	ctx := context.Background()
	db, catalogReader, _, base, _ := draftFixture(t)
	clock := time.Now().UTC().Truncate(time.Microsecond)
	storePolicy := DraftPolicy{TTL: 24 * time.Hour, DataPolicyRef: "fixture-only-no-production-approval", Limits: orderdraft.Limits{DeviceMaximumKnown: true, PSPMaximumKnown: true, DeviceMaximum: 10, PSPMaximumMinor: 100000, DeviceEvidenceRef: "synthetic-device-capability", PSPEvidenceRef: "synthetic-merchant-capability"}}
	drafts, err := NewDraftStore(ctx, db, storePolicy, func() time.Time { return time.Now().UTC() })
	require.NoError(t, err)
	terms, err := catalogReader.Select(ctx, base.OfferID)
	require.NoError(t, err)
	seedSafeInboundFixture(t, db, terms.Snapshot().PolicyHash, clock)
	_, err = db.Exec(`UPDATE inbound_guard_state SET observed_at=$1`, clock)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE inbound_policy_checks SET checked_at=$1::timestamptz,valid_until=$1::timestamptz+interval '100 years'`, clock)
	require.NoError(t, err)
	seedOpenSalesFixture(t, db)
	allocator, err := NewPeriodAllocator(ctx, db, func() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }, periodFixtureAuthority{}, periodFixtureAuthority{})
	require.NoError(t, err)
	worker, err := NewPaidApplicationWorker(allocator, 10, "t079-g10-measurement")
	require.NoError(t, err)
	journal, err := NewAttemptJournal(drafts)
	require.NoError(t, err)
	secret := strings.Repeat("g", 40)
	sim, err := payment.NewLocalPlategaSimulator(secret)
	require.NoError(t, err)
	server := httptest.NewServer(sim.Handler())
	t.Cleanup(server.Close)
	cfg := payment.ExactConfig{OrderReturnOrigin: "https://account.example.test", AllowedReturnOrigins: []string{"https://account.example.test"}, Endpoint: server.URL, MerchantID: payment.LocalSimulatorMerchant, Secret: secret, Fixture: true, Capabilities: integration.MerchantCapabilities{Provider: "platega", Merchant: payment.LocalSimulatorMerchant, Currency: "RUB", MinimumMinor: integration.IntCapability{Known: true, Value: 1}, MaximumMinor: integration.IntCapability{Known: true, Value: 100000}, ReferenceMaxBytes: integration.IntCapability{Known: true, Value: 2048}, RegistryRecovery: true, Scope: "synthetic"}, CurrentPayloadKey: "fixture_v1", PayloadKeys: map[string][]byte{"fixture_v1": bytes.Repeat([]byte{9}, 32)}, Timeout: time.Second}
	provider, err := payment.NewExactPlatega(cfg)
	require.NoError(t, err)
	checkout, err := NewSnapshotCheckout(journal, provider)
	require.NoError(t, err)
	money, err := NewMoneyStore(journal)
	require.NoError(t, err)
	latencies := make([]time.Duration, 0, 100)
	for range 100 {
		owner := uuid.NewString()
		_, err = db.Exec(`INSERT INTO users(id,verified_email,access_state,revision) VALUES($1,$2,'enabled',1)`, owner, owner+"@example.test")
		require.NoError(t, err)
		command := base
		command.ID, command.OwnerID, command.ExpectedAccountRevision = uuid.NewString(), owner, 1
		draft, createErr := drafts.CreateOrdinary(ctx, command)
		require.NoError(t, createErr)
		attempt := AttemptCommand{ID: uuid.NewString(), OrderID: draft.ID, OwnerID: owner, Provider: "platega", Merchant: payment.LocalSimulatorMerchant, SnapshotHash: draft.Quote.Hash()}
		invoice, openErr := checkout.Open(ctx, attempt)
		require.NoError(t, openErr)
		record, readErr := journal.Read(ctx, attempt.ID, owner)
		require.NoError(t, readErr)
		transition, requestErr := http.NewRequest(http.MethodPost, server.URL+"/__sim/transactions/"+invoice.ExternalTx+"/CONFIRMED", nil)
		require.NoError(t, requestErr)
		transition.Header.Set("X-MerchantId", payment.LocalSimulatorMerchant)
		transition.Header.Set("X-Secret", secret)
		response, sendErr := server.Client().Do(transition)
		require.NoError(t, sendErr)
		response.Body.Close()
		require.Equal(t, http.StatusOK, response.StatusCode)
		status, lookupErr := provider.Lookup(ctx, exactAttemptContext(record), invoice.ExternalTx)
		require.NoError(t, lookupErr)
		paidAt, ref, timeErr := provider.SimulatedPaidTime(ctx, status)
		require.NoError(t, timeErr)
		_, recordErr := money.RecordVerified(ctx, status, ServerPaidTime{Provider: "platega", Merchant: payment.LocalSimulatorMerchant, Transaction: invoice.ExternalTx, Reference: ref, PaidAt: paidAt, Known: true})
		require.NoError(t, recordErr)
		workerCtx := actor.WithContext(ctx, actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: "t079-g10-measurement"})
		require.NoError(t, worker.Run(workerCtx))
		var state string
		require.NoError(t, db.QueryRow(`SELECT state FROM fulfillment_jobs WHERE order_id=$1`, draft.ID).Scan(&state))
		require.Equal(t, "allocated", state)
		var generation, devices int
		require.NoError(t, db.QueryRow(`SELECT generation,devices FROM account_entitlement_projection WHERE user_id=$1`, owner).Scan(&generation, &devices))
		require.Positive(t, generation)
		require.Equal(t, 4, devices)
		latencies = append(latencies, time.Since(paidAt))
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p95 := latencies[int(math.Ceil(.95*float64(len(latencies))))-1]
	p99 := latencies[int(math.Ceil(.99*float64(len(latencies))))-1]
	require.LessOrEqual(t, p95, 60*time.Second)
	require.LessOrEqual(t, p99, 180*time.Second)
	var payments, periods int
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM financial_events WHERE kind='paid'),(SELECT count(*) FROM access_periods WHERE source_kind='paid')`).Scan(&payments, &periods))
	require.GreaterOrEqual(t, payments, 100)
	require.GreaterOrEqual(t, periods, 100)
	t.Logf("paid→account_entitlement_projection n=100 p95=%s p99=%s; local simulator; Panel/Node ACK excluded", p95, p99)
}
