package v1candidate

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/payment"
)

type exportReaderFixture struct{ raw []byte }

func (e *exportReaderFixture) ReadAttemptExport(_ context.Context, _ string) ([]byte, error) {
	return e.raw, nil
}

func TestAttemptExportSQLLostCreateLinksOnlyVerifiedTransaction(t *testing.T) {
	db, checkout, _, command, sim, authority, _, owner, _ := resolutionFixture(t)
	sim.mu.Lock()
	payload := sim.payload
	sim.mu.Unlock()
	row := map[string]string{"recordId": checkoutTx, "payload": payload}
	raw, err := json.Marshal([]map[string]string{row})
	require.NoError(t, err)
	source := &exportReaderFixture{raw: raw}
	proof, err := NewAttemptExportEvidence(checkout.provider.(*payment.ExactPlatega), source)
	require.NoError(t, err)
	resolver, err := NewSnapshotAttemptResolver(checkout.journal, authority, proof)
	require.NoError(t, err)
	// Ambiguous provider exports cannot attach a transaction or cause a retry.
	source.raw, err = json.Marshal([]map[string]string{row, row})
	require.NoError(t, err)
	_, err = resolver.Resolve(owner, command)
	require.ErrorIs(t, err, ErrResolutionProof)
	a, err := checkout.journal.Read(context.Background(), command.Attempt.ID, command.Attempt.OwnerID)
	require.NoError(t, err)
	require.Empty(t, a.ExternalTx)
	source.raw = raw
	result, err := resolver.Resolve(owner, command)
	require.NoError(t, err)
	require.Equal(t, checkoutTx, result.ExternalTx)
	require.True(t, result.LinkedWithoutURL)
	replay, err := resolver.Resolve(owner, command)
	require.NoError(t, err)
	require.True(t, replay.Duplicate)
	require.EqualValues(t, 1, sim.creates.Load())
	// A later authenticated poll settles this exact linked attempt once, even
	// when the provider exposes neither payment URL nor provider paid time.
	sim.mode.Store("confirmed")
	a, err = checkout.journal.Read(context.Background(), command.Attempt.ID, command.Attempt.OwnerID)
	require.NoError(t, err)
	money, err := NewMoneyStore(checkout.journal)
	require.NoError(t, err)
	poll, err := VerifiedPaymentPoll(money, checkout.provider, nil)
	require.NoError(t, err)
	for range 2 {
		require.NoError(t, poll(context.Background(), a))
	}
	events, jobs, rights := moneyCounts(t, db)
	require.Equal(t, 1, events)
	require.Equal(t, 1, jobs)
	require.Zero(t, rights)
	a, err = checkout.journal.Read(context.Background(), command.Attempt.ID, command.Attempt.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "terminal", a.State)
	require.Equal(t, checkoutTx, a.ExternalTx)
	require.EqualValues(t, 1, sim.creates.Load())
}

func TestProviderExportSQLRecoversUnknownWithoutDuplicateCreate(t *testing.T) {
	db, checkout, _, command, sim, authority, _, owner, _ := resolutionFixture(t)
	provider := checkout.provider.(*payment.ExactPlatega)
	evidence, err := NewProviderAttemptExportEvidence(provider, checkout.journal.drafts.now)
	require.NoError(t, err)
	resolver, err := NewSnapshotAttemptResolver(checkout.journal, authority, evidence)
	require.NoError(t, err)
	command.EvidenceRef = "provider_export"
	noCharge := command
	noCharge.ID = id(9699)
	noCharge.Action = "no_charge"
	_, err = resolver.Resolve(owner, noCharge)
	require.ErrorIs(t, err, ErrNoChargeProof)
	result, err := resolver.Resolve(owner, command)
	require.NoError(t, err)
	require.True(t, result.LinkedWithoutURL)
	require.Equal(t, checkoutTx, result.ExternalTx)
	result, err = resolver.Resolve(owner, command)
	require.NoError(t, err)
	require.True(t, result.Duplicate)
	require.EqualValues(t, 1, sim.creates.Load())
	sim.mode.Store("confirmed")
	a, err := checkout.journal.Read(context.Background(), command.Attempt.ID, command.Attempt.OwnerID)
	require.NoError(t, err)
	money, err := NewMoneyStore(checkout.journal)
	require.NoError(t, err)
	poll, err := VerifiedPaymentPoll(money, provider, nil)
	require.NoError(t, err)
	for range 2 {
		require.NoError(t, poll(context.Background(), a))
	}
	events, jobs, _ := moneyCounts(t, db)
	require.Equal(t, 1, events)
	require.Equal(t, 1, jobs)
}
