package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"remnawave-fusion/internal/domain/billing"
	"remnawave-fusion/internal/domain/catalog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func schemaFixture(kind string, version int, raw json.RawMessage, hash string, quantity, amountMinor int64, currency string) (json.RawMessage, error) {
	if kind != "ordinary_period" || version != 1 {
		return nil, ErrSnapshotUnsupported
	}
	var snapshot catalog.Snapshot
	if err := strictRecoveryJSON(raw, &snapshot); err != nil {
		return nil, err
	}
	terms, err := catalog.RestoreOwned(snapshot, hash)
	if err != nil {
		return nil, err
	}
	if quantity < 3 || currency != terms.Snapshot().Currency {
		return nil, ErrInvalid
	}
	money, err := terms.BillingTerms()
	if err != nil {
		return nil, err
	}
	calculation, err := billing.Amount(money, terms.Snapshot().BaseMinor, quantity-3, terms.Snapshot().DurationDays*86400)
	if err != nil || calculation.Decision != "ready" || calculation.AmountMinor != amountMinor {
		return nil, ErrInvalid
	}
	return json.Marshal(terms.Snapshot())
}
func contextFixture(t *testing.T) (Prepared, ServerContext) {
	t.Helper()
	policy, err := catalog.NewPolicy(catalog.ServerPolicy{ID: "30000000-0000-4000-8000-000000000001", Revision: 1, IncludedDevices: 3, SquadUUIDs: []string{"40000000-0000-4000-8000-000000000001"}})
	require.NoError(t, err)
	offer, err := catalog.NewOffer(policy, catalog.ServerOffer{ID: "50000000-0000-4000-8000-000000000001", PolicyID: policy.Snapshot().ID, Revision: 1, DurationDays: 1, BaseMinor: 101, SeatRateMinor: 103, RateBasisSeconds: 86400, PSPMinimumMinor: 1, IncludedDevices: 3, Currency: "RUB", SaleState: "available", Rounding: "half_up"})
	require.NoError(t, err)
	terms, err := offer.Select()
	require.NoError(t, err)
	raw, err := json.Marshal(terms.Snapshot())
	require.NoError(t, err)
	user := "70000000-0000-4000-8000-000000000001"
	value := ServerContext{Version: 1, OrderID: bindingFixture().OrderID, OwnerID: user, Kind: "ordinary_period", AccountRevision: 1, Quantity: 4, AmountMinor: 204, Currency: "RUB", SnapshotVersion: 1, SnapshotHash: terms.Hash(), Snapshot: raw, Mapping: Mapping{UserID: user, VerifiedEmail: "private@example.test"}, CreatedAt: time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC), ValidUntil: time.Date(2028, 2, 29, 0, 1, 0, 0, time.UTC), DataPolicyRef: "fixture-only-no-production-approval"}
	prepared, err := NewPreparedFromServer(user, value, schemaFixture)
	require.NoError(t, err)
	return prepared, value
}

// fakeRemoteAssertions is UNIT ONLY. It does not convert LocalStore into an
// off-node service or provide real private/WORM/retention integration evidence.
type fakeRemoteAssertions struct {
	*LocalStore
	failStage        string
	writtenThenError bool
	stages           []string
	mu               sync.Mutex
}

func (s *fakeRemoteAssertions) Facts(context.Context) (StoreFacts, error) {
	return StoreFacts{Private: true, WriteOnce: true, OffNode: true, EvidenceRef: "simulated-unit-contract-not-integration", DataPolicyRef: "fixture-only-no-production-approval"}, nil
}
func (s *fakeRemoteAssertions) PutIfAbsent(ctx context.Context, e Envelope) (Stored, error) {
	s.mu.Lock()
	s.stages = append(s.stages, e.Binding().Stage)
	s.mu.Unlock()
	if e.Binding().Stage == s.failStage {
		if s.writtenThenError {
			_, err := s.LocalStore.PutIfAbsent(ctx, e)
			if err != nil {
				return Stored{}, err
			}
		}
		return Stored{}, errors.New("synthetic storage outage")
	}
	return s.LocalStore.PutIfAbsent(ctx, e)
}
func flowStore(t *testing.T) *fakeRemoteAssertions {
	t.Helper()
	s, err := NewLocalStore(filepath.Join(t.TempDir(), "vault"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, s.Close()) })
	return &fakeRemoteAssertions{LocalStore: s}
}
func attemptFixture() Attempt {
	return Attempt{ID: "80000000-0000-4000-8000-000000000001", Provider: "fixture-provider", Merchant: "fixture-merchant", CreatedAt: time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC)}
}
func invoiceFixture(p Prepared, a Attempt) Invoice {
	return Invoice{Provider: a.Provider, Merchant: a.Merchant, OrderID: p.OrderID(), OwnerID: p.OwnerID(), SnapshotHash: p.data.SnapshotHash, ExternalTx: "fixture-tx-1", PayURL: "https://pay.example.test/fixture?token=synthetic-url-secret", AmountMinor: p.data.AmountMinor, Currency: p.data.Currency}
}
func TestRecoveryContextFreezeAndStrictRestore(t *testing.T) {
	p, input := contextFixture(t)
	original := p.bytes()
	input.Snapshot[0] = '['
	input.Mapping.VerifiedEmail = "changed@example.test"
	require.Equal(t, string(original), string(p.bytes()))
	_, err := NewPreparedFromServer("70000000-0000-4000-8000-000000000002", input, schemaFixture)
	require.ErrorIs(t, err, ErrInvalid)
	_, input = contextFixture(t)
	input.DataPolicyRef = ""
	_, err = NewPreparedFromServer(input.OwnerID, input, schemaFixture)
	require.ErrorIs(t, err, ErrPolicyRequired)
	_, input = contextFixture(t)
	_, err = NewPreparedFromServer(input.OwnerID, input, nil)
	require.ErrorIs(t, err, ErrSnapshotUnsupported)
	key, sealer := keyFixture(t)
	e, err := sealer.Seal(Binding{OrderID: p.OrderID(), Stage: "prepared"}, p.bytes())
	require.NoError(t, err)
	plain, err := OpenUnverified(key, e)
	require.NoError(t, err)
	restored, err := DecodePreparedUnverified(e, plain, p.OwnerID(), schemaFixture)
	require.NoError(t, err)
	require.Equal(t, p.data.SnapshotHash, restored.UnverifiedServerContext().SnapshotHash)
	_, err = DecodePreparedUnverified(e, []byte(strings.Replace(string(plain), `"version":1`, `"version":1,"VERSION":1`, 1)), p.OwnerID(), schemaFixture)
	require.ErrorIs(t, err, ErrInvalid)
	_, err = DecodePreparedUnverified(e, plain, "70000000-0000-4000-8000-000000000002", schemaFixture)
	require.ErrorIs(t, err, ErrInvalid)
}
func TestRecoveryFlowRequiresRealVaultAndNoCreateOnFailure(t *testing.T) {
	_, sealer := keyFixture(t)
	p, _ := contextFixture(t)
	store := flowStore(t)
	calls := 0
	create := func(_ context.Context, a Attempt) (Invoice, error) { calls++; return invoiceFixture(p, a), nil }
	guard, err := NewGuard(sealer, store.LocalStore, p.data.DataPolicyRef)
	require.NoError(t, err)
	_, err = guard.Create(context.Background(), p, attemptFixture(), create)
	require.ErrorIs(t, err, ErrVaultRequired)
	require.Zero(t, calls)
	var nilStore *LocalStore
	_, err = NewGuard(sealer, nilStore, p.data.DataPolicyRef)
	require.ErrorIs(t, err, ErrPolicyRequired)
	store.failStage = "prepared"
	guard, err = NewGuard(sealer, store, p.data.DataPolicyRef)
	require.NoError(t, err)
	invoice, err := guard.Create(context.Background(), p, attemptFixture(), create)
	require.ErrorIs(t, err, ErrUnconfirmed)
	require.Empty(t, invoice.PayURL)
	require.Zero(t, calls)
}
func TestRecoveryFlowSupplementBeforeURLAndUnknownRetry(t *testing.T) {
	for _, mode := range []string{"success", "unknown_create", "supplement_failure", "intent_ack_loss"} {
		t.Run(mode, func(t *testing.T) {
			key, sealer := keyFixture(t)
			p, _ := contextFixture(t)
			store := flowStore(t)
			guard, err := NewGuard(sealer, store, p.data.DataPolicyRef)
			require.NoError(t, err)
			calls := 0
			a := attemptFixture()
			if mode == "supplement_failure" {
				store.failStage = "transaction"
			}
			if mode == "intent_ack_loss" {
				store.failStage = "create_intent"
				store.writtenThenError = true
			}
			create := func(ctx context.Context, a Attempt) (Invoice, error) {
				calls++
				_, e := store.Head(ctx, Binding{OrderID: p.OrderID(), Stage: "prepared"})
				require.NoError(t, e)
				_, e = store.Head(ctx, Binding{OrderID: p.OrderID(), AttemptID: a.ID, Stage: "create_intent"})
				require.NoError(t, e)
				if mode == "unknown_create" {
					return Invoice{}, errors.New("synthetic response lost")
				}
				return invoiceFixture(p, a), nil
			}
			result, err := guard.Create(context.Background(), p, a, create)
			if mode == "success" {
				require.NoError(t, err)
				require.NotEmpty(t, result.PayURL)
				record, e := store.read(context.Background(), Binding{OrderID: p.OrderID(), AttemptID: a.ID, Stage: "transaction"})
				require.NoError(t, e)
				plain, e := OpenUnverified(key, record)
				require.NoError(t, e)
				require.NotContains(t, string(plain), "synthetic-url-secret")
				require.NotContains(t, string(plain), "pay_url")
				require.Contains(t, string(plain), "fixture-tx-1")
			} else {
				require.Error(t, err)
				require.Empty(t, result.PayURL)
			}
			expected := 1
			if mode == "intent_ack_loss" {
				expected = 0
			}
			require.Equal(t, expected, calls)
			_, err = guard.Create(context.Background(), p, a, create)
			require.ErrorIs(t, err, ErrResolution)
			require.Equal(t, expected, calls, "same attempt must never blindly create again")
		})
	}
}
func TestRecoveryFlowConcurrentAttemptHasOneCreate(t *testing.T) {
	_, sealer := keyFixture(t)
	p, _ := contextFixture(t)
	store := flowStore(t)
	guard, err := NewGuard(sealer, store, p.data.DataPolicyRef)
	require.NoError(t, err)
	var calls atomic.Int32
	results := make(chan error, 4)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := guard.Create(context.Background(), p, attemptFixture(), func(_ context.Context, a Attempt) (Invoice, error) { calls.Add(1); return invoiceFixture(p, a), nil })
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		} else {
			require.ErrorIs(t, err, ErrResolution)
		}
	}
	require.Equal(t, 1, success)
	require.Equal(t, int32(1), calls.Load())
	_, err = store.Head(context.Background(), Binding{OrderID: p.OrderID(), AttemptID: attemptFixture().ID, Stage: "transaction"})
	require.NoError(t, err)
	// Only encrypted records exist; no invoice URL/source text is written to disk.
	entries, err := os.ReadDir(store.LocalStore.root.Name())
	require.NoError(t, err)
	require.Len(t, entries, 3)
}

func TestRecoveryFlowResolveAndRejectMismatches(t *testing.T) {
	_, sealer := keyFixture(t)
	p, _ := contextFixture(t)
	a := attemptFixture()
	t.Run("resolve_only_after_intent", func(t *testing.T) {
		store := flowStore(t)
		g, err := NewGuard(sealer, store, p.data.DataPolicyRef)
		require.NoError(t, err)
		lookups := 0
		lookup := func(context.Context, Attempt) (Invoice, error) { lookups++; return invoiceFixture(p, a), nil }
		result, err := g.Resolve(context.Background(), p, a, lookup)
		require.ErrorIs(t, err, ErrResolution)
		require.Empty(t, result.PayURL)
		require.Zero(t, lookups)
		require.ErrorIs(t, g.Observe(context.Background(), p, a, "fixture-tx-1"), ErrResolution)
		_, err = g.Create(context.Background(), p, a, func(context.Context, Attempt) (Invoice, error) { return Invoice{}, errors.New("lost create response") })
		require.ErrorIs(t, err, ErrResolution)
		wrong := a
		wrong.Merchant = "another-merchant"
		_, err = g.Resolve(context.Background(), p, wrong, lookup)
		require.ErrorIs(t, err, ErrResolution)
		require.Zero(t, lookups)
		store.failStage = "transaction"
		result, err = g.Resolve(context.Background(), p, a, lookup)
		require.ErrorIs(t, err, ErrUnconfirmed)
		require.Empty(t, result.PayURL)
		store.failStage = ""
		result, err = g.Resolve(context.Background(), p, a, lookup)
		require.NoError(t, err)
		require.NotEmpty(t, result.PayURL)
		result, err = g.Resolve(context.Background(), p, a, lookup)
		require.NoError(t, err)
		require.NotEmpty(t, result.PayURL)
		// A different transaction cannot overwrite the first verified supplement.
		result, err = g.Resolve(context.Background(), p, a, func(context.Context, Attempt) (Invoice, error) {
			v := invoiceFixture(p, a)
			v.ExternalTx = "another-tx"
			return v, nil
		})
		require.Error(t, err)
		require.Empty(t, result.PayURL)
	})
	mutations := map[string]func(*Invoice){
		"merchant": func(v *Invoice) { v.Merchant = "other" }, "provider": func(v *Invoice) { v.Provider = "other" },
		"order": func(v *Invoice) { v.OrderID = "60000000-0000-4000-8000-000000000002" }, "owner": func(v *Invoice) { v.OwnerID = "70000000-0000-4000-8000-000000000002" },
		"snapshot": func(v *Invoice) { v.SnapshotHash = strings.Repeat("0", 64) }, "amount": func(v *Invoice) { v.AmountMinor++ }, "currency": func(v *Invoice) { v.Currency = "USD" },
		"transaction": func(v *Invoice) { v.ExternalTx = "bad\ntransaction" }, "url": func(v *Invoice) { v.PayURL = "http://pay.example.test" }, "url_credentials": func(v *Invoice) { v.PayURL = "https://user:secret@pay.example.test" },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			store := flowStore(t)
			g, err := NewGuard(sealer, store, p.data.DataPolicyRef)
			require.NoError(t, err)
			result, err := g.Create(context.Background(), p, a, func(context.Context, Attempt) (Invoice, error) { v := invoiceFixture(p, a); mutate(&v); return v, nil })
			require.ErrorIs(t, err, ErrResolution)
			require.Empty(t, result.PayURL)
			_, err = store.Head(context.Background(), Binding{OrderID: p.OrderID(), AttemptID: a.ID, Stage: "transaction"})
			require.Error(t, err)
		})
	}
	t.Run("supplement_ack_loss_confirmed", func(t *testing.T) {
		store := flowStore(t)
		store.failStage = "transaction"
		store.writtenThenError = true
		g, err := NewGuard(sealer, store, p.data.DataPolicyRef)
		require.NoError(t, err)
		result, err := g.Create(context.Background(), p, a, func(context.Context, Attempt) (Invoice, error) { return invoiceFixture(p, a), nil })
		require.NoError(t, err)
		require.NotEmpty(t, result.PayURL)
	})
	t.Run("prepared_ack_loss_confirmed", func(t *testing.T) {
		store := flowStore(t)
		store.failStage = "prepared"
		store.writtenThenError = true
		g, err := NewGuard(sealer, store, p.data.DataPolicyRef)
		require.NoError(t, err)
		result, err := g.Create(context.Background(), p, a, func(context.Context, Attempt) (Invoice, error) { return invoiceFixture(p, a), nil })
		require.NoError(t, err)
		require.NotEmpty(t, result.PayURL)
	})
}
func TestRecoveryContextRejectsMalformedInputs(t *testing.T) {
	_, input := contextFixture(t)
	changes := map[string]func(*ServerContext){"invalid_deadline": func(v *ServerContext) { v.ValidUntil = v.CreatedAt }, "amount_binding": func(v *ServerContext) { v.AmountMinor++ }, "quantity_binding": func(v *ServerContext) { v.Quantity++ }, "revision": func(v *ServerContext) { v.AccountRevision = 0 }, "quantity": func(v *ServerContext) { v.Quantity = 0 }, "amount": func(v *ServerContext) { v.AmountMinor = -1 }, "owner_mapping": func(v *ServerContext) { v.Mapping.UserID = "70000000-0000-4000-8000-000000000002" }, "unverified": func(v *ServerContext) { v.Mapping.VerifiedEmail = "" }, "kind": func(v *ServerContext) { v.Kind = "unknown" }, "version": func(v *ServerContext) { v.SnapshotVersion = 2 }, "hash": func(v *ServerContext) { v.SnapshotHash = strings.Repeat("0", 64) }}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			v := input
			change(&v)
			_, err := NewPreparedFromServer(input.OwnerID, v, schemaFixture)
			require.Error(t, err)
		})
	}
	for _, raw := range []string{`{"a":{"x":1,"X":2}}`, `{"unknown":1}`, `{"version":1} {}`, `{"version":1,"VERSION":1}`} {
		var target ServerContext
		require.Error(t, strictRecoveryJSON([]byte(raw), &target))
	}
	// UTC canonicalization and frozen snapshot remain independent of local TZ.
	v := input
	v.CreatedAt = input.CreatedAt.In(time.FixedZone("fixture", 9*3600))
	p, err := NewPreparedFromServer(input.OwnerID, v, schemaFixture)
	require.NoError(t, err)
	require.Equal(t, time.UTC, p.data.CreatedAt.Location())
	require.True(t, input.CreatedAt.Equal(p.data.CreatedAt))
}
