package v1candidate

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
)

type providerRefundFixture struct{ source *ProviderRefundEvidence }

func (f providerRefundFixture) AuthorizeRefund(ctx context.Context, tx *sql.Tx, p actor.Principal, now time.Time) error {
	return (&salesFixtureAuthority{}).AuthorizeSales(ctx, tx, p, now)
}
func (f providerRefundFixture) VerifyRefund(ctx context.Context, a AttemptRecord, ref string) (RefundFact, error) {
	return f.source.VerifyRefund(ctx, a, ref)
}

func TestProviderRefundEvidenceSQLConfirmsWithoutProviderTime(t *testing.T) {
	db, money, provider, command, sim, now, timing := moneyFixture(t)
	status := verifiedMoney(t, money, provider, command)
	_, err := money.RecordVerified(t.Context(), status, timing)
	require.NoError(t, err)
	sim.mu.Lock()
	payload := sim.payload
	sim.mu.Unlock()
	raw, err := json.Marshal(map[string]any{"id": checkoutTx, "status": "CHARGEBACKED", "amount": json.Number("2.04"), "currency": "RUB", "paymentMethod": 2, "payload": payload, "refundId": checkoutMerchant, "refundAmount": json.Number("1.00"), "refundStatus": "Succeeded"})
	require.NoError(t, err)
	r := httptest.NewRequest("POST", "https://fusion.example.test/callback", bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-MerchantId", checkoutMerchant)
	r.Header.Set("X-Secret", "synthetic-secret-only")
	callback, err := provider.DecodeWebhook(r)
	require.NoError(t, err)
	ref, err := money.RecordWebhook(t.Context(), callback)
	require.NoError(t, err)
	sim.mode.Store("refunded")
	source, err := NewProviderRefundEvidence(money.journal, provider)
	require.NoError(t, err)
	store, err := NewRefundStore(money.journal, providerRefundFixture{source})
	require.NoError(t, err)
	owner := salesOwner(*now)
	request := RefundRequestCommand{id(9791), "owner_request", "fixture_request", command, 100}
	_, err = store.Request(owner, request)
	require.NoError(t, err)
	result, err := store.Confirm(owner, RefundConfirmCommand{id(9792), request.ID, "owner_confirm", ref, command})
	require.NoError(t, err)
	var providerTime, confirmed sql.NullTime
	require.NoError(t, db.QueryRow(`SELECT provider_refunded_at,refund_confirmed_at FROM financial_events WHERE id=$1`, result.EventID).Scan(&providerTime, &confirmed))
	require.False(t, providerTime.Valid)
	require.True(t, confirmed.Valid)
}

func TestProviderRefundEvidenceSQLRequiresWebhookAndMatchingTerminalGET(t *testing.T) {
	db, money, provider, command, sim, _, _ := moneyFixture(t)
	sim.mu.Lock()
	payload := sim.payload
	sim.mu.Unlock()
	makeInbox := func(status string, amount json.Number) string {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"id": checkoutTx, "status": "CHARGEBACKED", "amount": json.Number("2.04"), "currency": "RUB", "paymentMethod": 2, "payload": payload, "refundId": checkoutMerchant, "refundAmount": amount, "refundStatus": status})
		require.NoError(t, err)
		r := httptest.NewRequest("POST", "https://fusion.example.test/callback", bytes.NewReader(raw))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-MerchantId", checkoutMerchant)
		r.Header.Set("X-Secret", "synthetic-secret-only")
		proof, err := provider.DecodeWebhook(r)
		require.NoError(t, err)
		id, err := money.RecordWebhook(context.Background(), proof)
		require.NoError(t, err)
		return id
	}
	ref := makeInbox("Succeeded", json.Number("1.00"))
	attempt, err := money.journal.Read(t.Context(), command.ID, command.OwnerID)
	require.NoError(t, err)
	source, err := NewProviderRefundEvidence(money.journal, provider)
	require.NoError(t, err)
	_, err = source.VerifyRefund(t.Context(), attempt, ref)
	require.ErrorIs(t, err, ErrRefundProof, "a callback alone is not verified")
	sim.mode.Store("refunded")
	fact, err := source.VerifyRefund(t.Context(), attempt, ref)
	require.NoError(t, err)
	require.True(t, fact.Confirmed)
	require.Equal(t, checkoutTx, fact.Transaction)
	require.Equal(t, checkoutMerchant, fact.ExternalRef)
	require.EqualValues(t, 100, fact.AmountMinor)
	require.True(t, fact.CompletedAt.IsZero(), "no provider completion time was supplied")
	declined := makeInbox("Declined", json.Number("1.00"))
	_, err = source.VerifyRefund(t.Context(), attempt, declined)
	require.ErrorIs(t, err, ErrRefundProof)
	_, err = source.VerifyRefund(t.Context(), attempt, id(999999))
	require.ErrorIs(t, err, ErrRefundProof)
	events, jobs, rights := moneyCounts(t, db)
	require.Zero(t, events)
	require.Zero(t, jobs)
	require.Zero(t, rights)
}

func TestProviderRefundEvidenceSQLPartialRequiresMatchingOperationAndPreservesRights(t *testing.T) {
	db, m, provider, c, sim, now, timing := moneyFixture(t)
	_, err := m.RecordVerified(t.Context(), verifiedMoney(t, m, provider, c), timing)
	require.NoError(t, err)
	a, err := NewPeriodAllocator(t.Context(), db, m.journal.drafts.now, nil, nil)
	require.NoError(t, err)
	_, err = a.AllocatePaid(t.Context(), c.OrderID, c.OwnerID)
	require.NoError(t, err)
	const snapshot = `SELECT jsonb_agg(to_jsonb(p) ORDER BY id)::text FROM access_periods p`
	var before string
	require.NoError(t, db.QueryRow(snapshot).Scan(&before))
	sim.mu.Lock()
	payload := sim.payload
	sim.mu.Unlock()
	raw, err := json.Marshal(map[string]any{"id": checkoutTx, "status": "PARTIALLY_REFUNDED", "amount": json.Number("2.04"), "currency": "RUB", "paymentMethod": 2, "payload": payload, "refundId": checkoutMerchant, "refundAmount": json.Number("1.00"), "refundStatus": "Succeeded"})
	require.NoError(t, err)
	r := httptest.NewRequest("POST", "https://fixture.invalid/callback", bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-MerchantId", checkoutMerchant)
	r.Header.Set("X-Secret", "synthetic-secret-only")
	event, err := provider.DecodeWebhook(r)
	require.NoError(t, err)
	ref, err := m.RecordWebhook(t.Context(), event)
	require.NoError(t, err)
	source, err := NewProviderRefundEvidence(m.journal, provider)
	require.NoError(t, err)
	attempt, err := m.journal.Read(t.Context(), c.ID, c.OwnerID)
	require.NoError(t, err)
	for _, mode := range []string{"PARTIALLY_REFUNDED", "partial-refund-mismatch", "partial-refund-declined"} {
		sim.mode.Store(mode)
		_, err := source.VerifyRefund(t.Context(), attempt, ref)
		require.Error(t, err, mode)
	}
	sim.mode.Store("partial-refund-proven")
	store, err := NewRefundStore(m.journal, providerRefundFixture{source})
	require.NoError(t, err)
	owner := salesOwner(*now)
	req := RefundRequestCommand{id(9801), "owner_request", "partial_verified_test", c, 100}
	_, err = store.Request(owner, req)
	require.NoError(t, err)
	cmd := RefundConfirmCommand{ID: id(9802), RequestID: req.ID, Reason: "partial_confirm_test", ConfirmationRef: ref, Attempt: c}
	for range 2 {
		_, err = store.Confirm(owner, cmd)
		require.NoError(t, err)
	}
	var after string
	require.NoError(t, db.QueryRow(snapshot).Scan(&after))
	require.Equal(t, before, after, "financial confirmation must not alter any source period")
	var count, total int
	require.NoError(t, db.QueryRow(`SELECT count(*),sum(amount_minor) FROM financial_events WHERE kind='refund'`).Scan(&count, &total))
	require.Equal(t, 1, count)
	require.Equal(t, 100, total)
	basicRaw, err := json.Marshal(map[string]any{"id": checkoutTx, "status": "CHARGEBACKED", "amount": json.Number("2.04"), "currency": "RUB", "payload": payload})
	require.NoError(t, err)
	basicRequest := httptest.NewRequest("POST", "https://fixture.invalid/callback", bytes.NewReader(basicRaw))
	basicRequest.Header = r.Header.Clone()
	basicEvent, err := provider.DecodeWebhook(basicRequest)
	require.NoError(t, err)
	basicRef, err := m.RecordWebhook(t.Context(), basicEvent)
	require.NoError(t, err)
	sim.mode.Store("refunded")
	_, err = source.VerifyRefund(t.Context(), attempt, basicRef)
	require.ErrorIs(t, err, ErrRefundResolution, "full total after an accounted partial must not double count")
	_, err = m.ProcessInbox(t.Context(), basicRef, provider, nil)
	require.NoError(t, err)
	var state string
	require.NoError(t, db.QueryRow(`SELECT state FROM payment_inbox WHERE id=$1`, basicRef).Scan(&state))
	require.Equal(t, "resolution_required", state)
	require.NoError(t, db.QueryRow(`SELECT sum(amount_minor) FROM financial_events WHERE kind='refund'`).Scan(&total))
	require.Equal(t, 100, total)

}

func TestProviderRefundEvidenceSQLBasicFullChargebackHasTotalProvenanceAndNoRightsChange(t *testing.T) {
	db, m, provider, c, sim, now, timing := moneyFixture(t)
	_, err := m.RecordVerified(t.Context(), verifiedMoney(t, m, provider, c), timing)
	require.NoError(t, err)
	a, err := NewPeriodAllocator(t.Context(), db, m.journal.drafts.now, nil, nil)
	require.NoError(t, err)
	_, err = a.AllocatePaid(t.Context(), c.OrderID, c.OwnerID)
	require.NoError(t, err)
	var before string
	require.NoError(t, db.QueryRow(`SELECT jsonb_agg(to_jsonb(p) ORDER BY id)::text FROM access_periods p`).Scan(&before))
	sim.mu.Lock()
	payload := sim.payload
	sim.mu.Unlock()
	raw, err := json.Marshal(map[string]any{"id": checkoutTx, "status": "CHARGEBACKED", "amount": json.Number("2.04"), "currency": "RUB", "payload": payload})
	require.NoError(t, err)
	r := httptest.NewRequest("POST", "https://fixture.invalid/callback", bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-MerchantId", checkoutMerchant)
	r.Header.Set("X-Secret", "synthetic-secret-only")
	event, err := provider.DecodeWebhook(r)
	require.NoError(t, err)
	ref, err := m.RecordWebhook(t.Context(), event)
	require.NoError(t, err)
	source, err := NewProviderRefundEvidence(m.journal, provider)
	require.NoError(t, err)
	attempt, err := m.journal.Read(t.Context(), c.ID, c.OwnerID)
	require.NoError(t, err)
	_, err = source.VerifyRefund(t.Context(), attempt, ref)
	require.ErrorIs(t, err, ErrRefundProof, "callback without authoritative full GET proves no refund")
	sim.mode.Store("refunded")
	fact, err := source.VerifyRefund(t.Context(), attempt, ref)
	require.NoError(t, err)
	require.Equal(t, "full_transaction_status", fact.EvidenceKind)
	require.Equal(t, checkoutTx, fact.ExternalRef)
	require.True(t, fact.CompletedAt.IsZero())
	require.EqualValues(t, 204, fact.AmountMinor)
	require.NotEqual(t, refundSource(fact), refundSource(RefundFact{Provider: fact.Provider, Merchant: fact.Merchant, ExternalRef: fact.ExternalRef}), "total proof must not collide with an operation source")
	store, err := NewRefundStore(m.journal, providerRefundFixture{source})
	require.NoError(t, err)
	req := RefundRequestCommand{id(9811), "owner_request", "full_bank_refund", c, 204}
	owner := salesOwner(*now)
	_, err = store.Request(owner, req)
	require.NoError(t, err)
	cmd := RefundConfirmCommand{ID: id(9812), RequestID: req.ID, Reason: "full_bank_confirm", ConfirmationRef: ref, Attempt: c}
	for range 2 {
		_, err = store.Confirm(owner, cmd)
		require.NoError(t, err)
	}
	var count, total int
	require.NoError(t, db.QueryRow(`SELECT count(*),sum(amount_minor) FROM financial_events WHERE kind='refund'`).Scan(&count, &total))
	require.Equal(t, 1, count)
	require.Equal(t, 204, total)
	var after string
	require.NoError(t, db.QueryRow(`SELECT jsonb_agg(to_jsonb(p) ORDER BY id)::text FROM access_periods p`).Scan(&after))
	require.Equal(t, before, after)
}
