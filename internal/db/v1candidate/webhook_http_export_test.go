package v1candidate

import (
	"database/sql"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"net/http"
	"remnawave-fusion/internal/payment"
	"strings"
	"testing"
)

func CanonicalWebhookHTTPFixture(t *testing.T) (*sql.DB, *MoneyStore, *payment.ExactPlatega, func() *http.Request) {
	t.Helper()
	db, m, provider, _, sim, _, _ := moneyFixture(t)
	sim.mu.Lock()
	payload := sim.payload
	sim.mu.Unlock()
	raw, err := json.Marshal(map[string]any{"id": checkoutTx, "status": "CONFIRMED", "amount": json.Number("2.04"), "currency": "RUB", "paymentMethod": 2, "payload": payload, "paid_at": "1900-01-01T00:00:00Z"})
	require.NoError(t, err)
	return db, m, provider, func() *http.Request {
		request, err := http.NewRequest("POST", "http://owned.invalid/payment/webhook/platega", strings.NewReader(string(raw)))
		require.NoError(t, err)
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-MerchantId", checkoutMerchant)
		request.Header.Set("X-Secret", "synthetic-secret-only")
		return request
	}
}
