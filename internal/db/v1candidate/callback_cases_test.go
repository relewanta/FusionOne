package v1candidate

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCallbackCasesSQLDuplicatesReorderingPreservePaidRights(t *testing.T) {
	db, m, provider, c, sim, _, timing := moneyFixture(t)
	ctx := context.Background()
	_, err := m.RecordVerified(ctx, verifiedMoney(t, m, provider, c), timing)
	require.NoError(t, err)
	a, err := NewPeriodAllocator(ctx, db, m.journal.drafts.now, nil, nil)
	require.NoError(t, err)
	_, err = a.AllocatePaid(ctx, c.OrderID, c.OwnerID)
	require.NoError(t, err)
	var baseline string
	const snapshot = `SELECT md5(COALESCE((SELECT jsonb_agg(to_jsonb(p) ORDER BY id)::text FROM access_periods p),''))`
	require.NoError(t, db.QueryRow(snapshot).Scan(&baseline))
	for _, tc := range []struct{ callback, current, refund string }{
		{"DISPUTED", "DISPUTED", ""},
		{"CONFIRMED", "confirmed", ""},
		{"CANCELED", "confirmed", ""},
		{"PARTIALLY_REFUNDED", "PARTIALLY_REFUNDED", "Succeeded"},
		{"PARTIALLY_REFUNDED", "PARTIALLY_REFUNDED", "Declined"},
		{"DISPUTED", "confirmed", ""},
		{"CHARGEBACKED", "refunded", "Succeeded"},
	} {
		t.Run(tc.callback+tc.current+tc.refund, func(t *testing.T) {
			sim.mode.Store(tc.current)
			sim.mu.Lock()
			payload := sim.payload
			sim.mu.Unlock()
			body := map[string]any{"id": checkoutTx, "status": tc.callback, "amount": json.Number("2.04"), "currency": "RUB", "paymentMethod": 2, "payload": payload}
			if tc.refund != "" {
				body["refundId"] = uuid.NewString()
				body["refundStatus"] = tc.refund
				body["refundAmount"] = json.Number("0.50")
				body["refundedAmount"] = json.Number("0.50")
				body["refundableAmount"] = json.Number("1.54")
			}
			raw, err := json.Marshal(body)
			require.NoError(t, err)
			r := httptest.NewRequest("POST", "https://fixture.invalid/callback", bytes.NewReader(raw))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-MerchantId", checkoutMerchant)
			r.Header.Set("X-Secret", "synthetic-secret-only")
			e, err := provider.DecodeWebhook(r)
			require.NoError(t, err)
			id, err := m.RecordWebhook(ctx, e)
			require.NoError(t, err)
			for range 2 {
				again, err := m.RecordWebhook(ctx, e)
				require.NoError(t, err)
				require.Equal(t, id, again)
				_, err = m.ProcessInbox(ctx, id, provider, nil)
				require.NoError(t, err)
			}
			var after string
			require.NoError(t, db.QueryRow(snapshot).Scan(&after))
			require.Equal(t, baseline, after)
			events, jobs, rights := moneyCounts(t, db)
			require.Equal(t, 1, events)
			require.Equal(t, 1, jobs)
			require.Equal(t, 1, rights)
			var refunds int
			require.NoError(t, db.QueryRow(`SELECT count(*) FROM financial_events WHERE kind='refund'`).Scan(&refunds))
			require.Zero(t, refunds)
			if operatorPaymentStatus(tc.callback) {
				var cases int
				require.NoError(t, db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='payment_provider_case' AND safe_diff->>'inbox_id'=$1`, id).Scan(&cases))
				require.Equal(t, 1, cases)
			}
		})
	}
}

func TestCallbackStatusesUpgradeSQLHeldConcurrentAndDrift(t *testing.T) {
	previous := func() *sql.DB {
		db := previousRefundTimingDB(t)
		exec(t, db, refundTimingSQL)
		h, err := catalogHash(t.Context(), db)
		require.NoError(t, err)
		exec(t, db, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2`, preCallbackStatusesFingerprint(), h)
		return db
	}
	db := previous()
	var wg sync.WaitGroup
	errors := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); errors <- UpgradeCallbackStatuses(t.Context(), db) }()
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		require.NoError(t, err)
	}
	require.NoError(t, Verify(t.Context(), db, Fingerprint()))
	unheld := previous()
	exec(t, unheld, `UPDATE security_recovery_state SET recovery_hold=false`)
	require.Error(t, UpgradeCallbackStatuses(t.Context(), unheld))
	drift := previous()
	exec(t, drift, `ALTER TABLE users ADD COLUMN unexpected integer`)
	require.Error(t, UpgradeCallbackStatuses(t.Context(), drift))
}
