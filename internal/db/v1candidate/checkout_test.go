package v1candidate

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/contracts/integration"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/recovery"
)

const checkoutMerchant = "90000000-0000-4000-8000-000000000001"
const checkoutTx = "90000000-0000-4000-8000-000000000002"

// Explicit TEST simulator facts, never an actual off-node/WORM assertion.
type checkoutVault struct {
	*recovery.LocalStore
	fail string
}

func (v *checkoutVault) Facts(context.Context) (recovery.StoreFacts, error) {
	return recovery.StoreFacts{Private: true, WriteOnce: true, OffNode: true, DataPolicyRef: "fixture-only-no-production-approval", EvidenceRef: "unit-simulation-not-external-proof"}, nil
}
func (v *checkoutVault) PutIfAbsent(ctx context.Context, e recovery.Envelope) (recovery.Stored, error) {
	if e.Binding().Stage == v.fail {
		return recovery.Stored{}, recovery.ErrUnconfirmed
	}
	return v.LocalStore.PutIfAbsent(ctx, e)
}

type checkoutSimulator struct {
	merchant             string
	mode                 atomic.Value
	creates              atomic.Int32
	transactions         atomic.Int32
	lookups              atomic.Int32
	mu                   sync.Mutex
	payload              string
	nextTransaction      string
	returnURL, failedURL string
	invoices             map[string]struct {
		Payload string
		Amount  json.Number
	}
}

type checkoutDeadlineProbe struct{ CheckoutTransport }

func (p checkoutDeadlineProbe) Create(ctx context.Context, e payment.ExactContext, observe func(string, string, time.Time) error) (recovery.Invoice, error) {
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) < 20*time.Second {
		return recovery.Invoice{}, context.DeadlineExceeded
	}
	return p.CheckoutTransport.Create(ctx, e, observe)
}

type checkoutCustomerProbe struct {
	CheckoutTransport
	fail   atomic.Bool
	checks atomic.Int32
}

func (p *checkoutCustomerProbe) ReadyCustomer(context.Context, payment.ExactContext) (string, error) {
	p.checks.Add(1)
	if p.fail.Load() {
		return "", payment.ErrCustomerEmailRequired
	}
	return "buyer@example.test", nil
}

func (p *checkoutCustomerProbe) CreateWithCustomer(ctx context.Context, e payment.ExactContext, _ string, observe func(string, string, time.Time) error) (recovery.Invoice, error) {
	return p.CheckoutTransport.Create(ctx, e, observe)
}

func (s *checkoutSimulator) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	mode := s.mode.Load().(string)
	merchant := s.merchant
	if merchant == "" {
		merchant = checkoutMerchant
	}
	w.Header().Set("Content-Type", "application/json")
	if r.Header.Get("X-MerchantId") != merchant || r.Header.Get("X-Secret") != "synthetic-secret-only" {
		w.WriteHeader(401)
		return
	}
	if r.Method == "POST" && r.URL.Path == "/transaction/export/json" {
		var q struct {
			TimeZoneID string `json:"timeZoneId"`
		}
		if json.NewDecoder(r.Body).Decode(&q) != nil || q.TimeZoneID != "UTC" {
			w.WriteHeader(400)
			return
		}
		s.mu.Lock()
		rows := make([]map[string]string, 0, len(s.invoices))
		for id, invoice := range s.invoices {
			rows = append(rows, map[string]string{"recordId": id, "payload": invoice.Payload})
		}
		s.mu.Unlock()
		_ = json.NewEncoder(w).Encode(rows)
		return
	}
	if r.Method == "POST" && r.URL.Path == "/transaction/process" {
		s.creates.Add(1)
		if mode == "reject" {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"statusCode":400,"message":"synthetic no-side-effect rejection"}`))
			return
		}
		var body struct {
			Payload        string
			Return         string `json:"return"`
			FailedURL      string `json:"failedUrl"`
			PaymentDetails struct{ Amount json.Number }
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			w.WriteHeader(400)
			return
		}
		s.mu.Lock()
		s.payload = body.Payload
		s.returnURL = body.Return
		s.failedURL = body.FailedURL
		transaction := s.nextTransaction
		if transaction == "" {
			transaction = checkoutTx
		}
		if s.invoices == nil {
			s.invoices = map[string]struct {
				Payload string
				Amount  json.Number
			}{}
		}
		s.invoices[transaction] = struct {
			Payload string
			Amount  json.Number
		}{body.Payload, body.PaymentDetails.Amount}
		s.mu.Unlock()
		s.transactions.Add(1)
		if mode == "timeout" {
			<-r.Context().Done()
			return
		}
		if mode == "lost_response" {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				conn.Close()
			}
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"transactionId": transaction, "merchantId": merchant, "status": "PENDING", "redirect": "https://merchant-specific.payments.example/fixture?opaque=private-link"})
		return
	}
	if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/transaction/") {
		s.lookups.Add(1)
		if mode == "lookup_failure" {
			w.WriteHeader(503)
			return
		}
		s.mu.Lock()
		transaction := strings.TrimPrefix(r.URL.Path, "/transaction/")
		record, ok := s.invoices[transaction]
		s.mu.Unlock()
		if !ok {
			w.WriteHeader(404)
			return
		}
		payload := record.Payload
		response := map[string]any{"id": transaction, "mechantId": merchant, "status": func() string {
			if strings.HasPrefix(mode, "partial-refund-") {
				return "PARTIALLY_REFUNDED"
			}
			if mode == "confirmed" {
				return "CONFIRMED"
			}
			if mode == "DISPUTED" || mode == "PARTIALLY_REFUNDED" || mode == "CANCELED" {
				return mode
			}
			if mode == "refunded" {
				return "CHARGEBACKED"
			}
			return "PENDING"
		}(), "paymentMethod": "SBPQR", "payload": payload, "paymentDetails": map[string]any{"amount": record.Amount, "currency": "RUB"}}
		if strings.HasPrefix(mode, "partial-refund-") {
			amount := json.Number("1.00")
			if mode == "partial-refund-mismatch" {
				amount = json.Number("0.99")
			}
			state := "Succeeded"
			if mode == "partial-refund-declined" {
				state = "Declined"
			}
			response["refunds"] = []any{map[string]any{"refundOperationId": merchant, "status": state, "amount": amount, "currency": "RUB"}}
		}
		_ = json.NewEncoder(w).Encode(response)
		return
	}
	w.WriteHeader(404)
}
func checkoutFixture(t *testing.T, provenReject bool) (*sql.DB, *Checkout, *AttemptJournal, AttemptCommand, *checkoutSimulator, *checkoutVault, *time.Time) {
	return checkoutFixtureScope(t, provenReject, "synthetic")
}

func checkoutFixtureScope(t *testing.T, provenReject bool, scope string) (*sql.DB, *Checkout, *AttemptJournal, AttemptCommand, *checkoutSimulator, *checkoutVault, *time.Time) {
	return checkoutFixtureScopeMerchant(t, provenReject, scope, checkoutMerchant)
}

func checkoutFixtureScopeMerchant(t *testing.T, provenReject bool, scope, merchant string) (*sql.DB, *Checkout, *AttemptJournal, AttemptCommand, *checkoutSimulator, *checkoutVault, *time.Time) {
	t.Helper()
	db, _, drafts, draftCommand, now := draftFixture(t)
	d, err := drafts.CreateOrdinary(context.Background(), draftCommand)
	require.NoError(t, err)
	seedOpenSalesFixture(t, db)
	journal, err := NewAttemptJournal(drafts)
	require.NoError(t, err)
	simulator := &checkoutSimulator{merchant: merchant}
	simulator.mode.Store("success")
	server := httptest.NewServer(simulator)
	t.Cleanup(server.Close)
	cfg := payment.ExactConfig{OrderReturnOrigin: "https://account.example.test", AllowedReturnOrigins: []string{"https://account.example.test"}, Endpoint: server.URL, MerchantID: merchant, Secret: "synthetic-secret-only", Fixture: true, Capabilities: integration.MerchantCapabilities{Provider: "platega", Merchant: merchant, Currency: "RUB", MinimumMinor: integration.IntCapability{Known: true, Value: 1}, MaximumMinor: integration.IntCapability{Known: true, Value: 100000}, ReferenceMaxBytes: integration.IntCapability{Known: true, Value: 2048}, RegistryRecovery: true, Scope: scope}, CurrentPayloadKey: "fixture_v1", PayloadKeys: map[string][]byte{"fixture_v1": bytes.Repeat([]byte{7}, 32)}, Timeout: 2 * time.Second}
	if provenReject {
		cfg.Definitive400EvidenceRef = "fixture_proven_rejection"
	}
	provider, err := payment.NewExactPlatega(cfg)
	require.NoError(t, err)
	private, err := rsa.GenerateKey(rand.Reader, 3072)
	require.NoError(t, err)
	mac := make([]byte, 32)
	_, err = rand.Read(mac)
	require.NoError(t, err)
	sealer, err := recovery.NewSealer(&private.PublicKey, mac)
	require.NoError(t, err)
	local, err := recovery.NewLocalStore(filepath.Join(t.TempDir(), "private-vault"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, local.Close()) })
	vault := &checkoutVault{LocalStore: local}
	guard, err := recovery.NewGuard(sealer, vault, "fixture-only-no-production-approval")
	require.NoError(t, err)
	checkout, err := NewCheckout(journal, guard, provider)
	require.NoError(t, err)
	return db, checkout, journal, AttemptCommand{ID: id(30), OrderID: d.ID, OwnerID: userA, Provider: "platega", Merchant: merchant, SnapshotHash: d.Quote.Hash()}, simulator, vault, now
}
func TestCheckoutSQLSuccessAndExactOwnedReplay(t *testing.T) {
	db, checkout, j, c, sim, _, _ := checkoutFixture(t, true)
	ctx := context.Background()
	invoice, err := checkout.Open(ctx, c)
	require.NoError(t, err)
	require.NotEmpty(t, invoice.PayURL)
	require.Equal(t, int64(204), invoice.AmountMinor)
	replay, err := checkout.Open(ctx, c)
	require.NoError(t, err)
	require.Equal(t, invoice.PayURL, replay.PayURL)
	require.Equal(t, int32(1), sim.creates.Load())
	require.Equal(t, int32(1), sim.transactions.Load())
	a, err := j.Read(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "pending", a.State)
	require.NotContains(t, fmt.Sprintf("%+v %#v", a, invoice), "private-link")
	wrong := c
	wrong.OwnerID = userB
	_, err = checkout.Open(ctx, wrong)
	require.ErrorIs(t, err, orderdraft.ErrUnavailable)
	other := c
	other.ID = id(31)
	_, err = checkout.Open(ctx, other)
	require.ErrorIs(t, err, ErrActivePurchase)
	require.Equal(t, int32(1), sim.creates.Load())
	reject(t, db, `UPDATE payment_attempts SET payment_url='https://other.example.test' WHERE id=$1`, c.ID)
	var money int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM financial_events`).Scan(&money))
	require.Zero(t, money, "invoice is NOT a payment")
}

func TestCheckoutCreateLeavesTimeForProviderResponse(t *testing.T) {
	_, checkout, _, c, _, _, _ := checkoutFixture(t, true)
	checkout.provider = checkoutDeadlineProbe{CheckoutTransport: checkout.provider}
	invoice, err := checkout.Open(context.Background(), c)
	require.NoError(t, err)
	require.NotEmpty(t, invoice.PayURL)
}

func TestCheckoutCustomerPreflightDoesNotBlockPendingResolution(t *testing.T) {
	_, checkout, _, c, sim, _, _ := checkoutFixture(t, true)
	probe := &checkoutCustomerProbe{CheckoutTransport: checkout.provider}
	checkout.provider = probe
	first, err := checkout.Open(context.Background(), c)
	require.NoError(t, err)
	require.NotEmpty(t, first.PayURL)
	probe.fail.Store(true)
	replayed, err := checkout.Open(context.Background(), c)
	require.NoError(t, err)
	require.Equal(t, first.PayURL, replayed.PayURL)
	require.EqualValues(t, 1, probe.checks.Load(), "pending attempt must resolve without rechecking contact details")
	require.EqualValues(t, 1, sim.creates.Load())
}

func TestCheckoutCustomerPreflightFailureIsDurableNoSend(t *testing.T) {
	_, checkout, journal, c, sim, _, _ := checkoutFixture(t, true)
	probe := &checkoutCustomerProbe{CheckoutTransport: checkout.provider}
	probe.fail.Store(true)
	checkout.provider = probe
	_, err := checkout.Open(context.Background(), c)
	require.ErrorIs(t, err, payment.ErrCustomerEmailRequired)
	attempt, err := journal.Read(context.Background(), c.ID, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "terminal", attempt.State)
	require.Equal(t, "local_no_send", attempt.ProviderStatus)
	require.Zero(t, sim.creates.Load(), "preflight failure must happen before Platega transport")

	probe.fail.Store(false)
	c.ID = id(31)
	invoice, err := checkout.Open(context.Background(), c)
	require.NoError(t, err)
	require.NotEmpty(t, invoice.PayURL)
	require.EqualValues(t, 1, sim.creates.Load())
}

func TestCheckoutSQLObservedIDSurvivesLookupFailure(t *testing.T) {
	_, checkout, j, c, sim, _, _ := checkoutFixture(t, true)
	ctx := context.Background()
	sim.mode.Store("lookup_failure")
	invoice, err := checkout.Open(ctx, c)
	require.ErrorIs(t, err, ErrAttemptResolution)
	require.Empty(t, invoice.PayURL)
	a, err := j.Read(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "unknown", a.State)
	require.Equal(t, checkoutTx, a.ExternalTx)
	require.NotEmpty(t, a.payURL)
	// New coordinator, same durable SQL/vault/transport: no in-memory invoice is
	// required and original verified mapping/context remains immutable.
	restarted, err := NewCheckout(j, checkout.guard, checkout.provider)
	require.NoError(t, err)
	sim.mode.Store("success")
	invoice, err = restarted.Resolve(ctx, c)
	require.NoError(t, err)
	require.NotEmpty(t, invoice.PayURL)
	require.Equal(t, int32(1), sim.creates.Load())
	a, err = j.Read(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "pending", a.State)
}
func TestCheckoutSQLVaultOutageBeforeAndAfterCreate(t *testing.T) {
	for _, stage := range []string{"prepared", "transaction"} {
		t.Run(stage, func(t *testing.T) {
			_, checkout, j, c, sim, vault, _ := checkoutFixture(t, true)
			ctx := context.Background()
			vault.fail = stage
			invoice, err := checkout.Open(ctx, c)
			require.Error(t, err)
			require.Empty(t, invoice.PayURL)
			a, err := j.Read(ctx, c.ID, c.OwnerID)
			require.NoError(t, err)
			if stage == "prepared" {
				require.Zero(t, sim.creates.Load())
				require.Equal(t, "local_no_send", a.ProviderStatus)
				require.Equal(t, "terminal", a.State)
				_, err = checkout.Open(ctx, c)
				require.ErrorIs(t, err, ErrCheckoutNotSent)
				vault.fail = ""
				c.ID = id(31)
				invoice, err = checkout.Open(ctx, c)
				require.NoError(t, err)
				require.NotEmpty(t, invoice.PayURL)
			} else {
				require.Equal(t, int32(1), sim.creates.Load())
				require.Equal(t, checkoutTx, a.ExternalTx)
				require.Equal(t, "unknown", a.State)
				vault.fail = ""
				invoice, err = checkout.Resolve(ctx, c)
				require.NoError(t, err)
				require.NotEmpty(t, invoice.PayURL)
				require.Equal(t, int32(1), sim.creates.Load())
			}
		})
	}
}
func TestCheckoutSQLAmbiguousResponseAndTTLNeverRecreate(t *testing.T) {
	for _, mode := range []string{"lost_response", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			_, checkout, j, c, sim, _, now := checkoutFixture(t, true)
			ctx := context.Background()
			sim.mode.Store(mode)
			invoice, err := checkout.Open(ctx, c)
			require.ErrorIs(t, err, ErrAttemptResolution)
			require.Empty(t, invoice.PayURL)
			require.Equal(t, int32(1), sim.transactions.Load())
			a, err := j.Read(ctx, c.ID, c.OwnerID)
			require.NoError(t, err)
			require.Equal(t, "unknown", a.State)
			require.Empty(t, a.ExternalTx)
			*now = now.Add(time.Hour)
			_, err = j.Abandon(ctx, c.ID, c.OwnerID)
			require.NoError(t, err)
			_, err = checkout.Open(ctx, c)
			require.ErrorIs(t, err, ErrAttemptResolution)
			c.ID = id(31)
			_, err = checkout.Open(ctx, c)
			require.ErrorIs(t, err, ErrActivePurchase)
			require.Equal(t, int32(1), sim.creates.Load())
			require.Equal(t, int32(1), sim.transactions.Load())
		})
	}
}

func TestCheckoutSQLDefiniteRejectionVsUnproven400(t *testing.T) {
	for _, proven := range []bool{false, true} {
		t.Run(fmt.Sprint(proven), func(t *testing.T) {
			_, checkout, j, c, sim, _, _ := checkoutFixture(t, proven)
			sim.mode.Store("reject")
			invoice, err := checkout.Open(context.Background(), c)
			require.Empty(t, invoice.PayURL)
			a, readErr := j.Read(context.Background(), c.ID, c.OwnerID)
			require.NoError(t, readErr)
			require.Zero(t, sim.transactions.Load())
			if proven {
				require.ErrorIs(t, err, ErrProviderRejected)
				require.Equal(t, "terminal", a.State)
			} else {
				require.ErrorIs(t, err, ErrAttemptResolution)
				require.Equal(t, "unknown", a.State)
			}
		})
	}
}

func TestCheckoutSQLConcurrentOpenHasOneProviderCreate(t *testing.T) {
	_, checkout, _, c, sim, _, _ := checkoutFixture(t, true)
	ctx := context.Background()
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := checkout.Open(ctx, c); errs <- err }()
	}
	wg.Wait()
	close(errs)
	success := 0
	for err := range errs {
		if err == nil {
			success++
		} else {
			require.ErrorIs(t, err, ErrAttemptResolution)
		}
	}
	require.GreaterOrEqual(t, success, 1)
	require.Equal(t, int32(1), sim.creates.Load())
	require.Equal(t, int32(1), sim.transactions.Load())
}
