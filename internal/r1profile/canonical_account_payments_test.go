package r1profile

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	orderdto "remnawave-fusion/internal/contracts/order"
)

func TestPaymentViewPreservesR1MoneyAndAccountStates(t *testing.T) {
	for _, tc := range []struct {
		status, want string
	}{
		{"paid", "provisioning"},
		{"access_pending", "provisioning"},
		{"purchased_scheduled", "fulfilled"},
		{"fulfilled", "fulfilled"},
		{"creating", "pending"},
		{"unknown", "pending"},
		{"resolution_required", "pending"},
	} {
		t.Run(tc.status, func(t *testing.T) {
			view := paymentView(orderdto.ReadView{Quote: orderdto.Quote{ID: "order-id", Kind: "ordinary_period", Status: tc.status, AmountMinor: 12345}, CreatedAt: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)})
			require.Equal(t, tc.want, view["status"])
			require.Equal(t, "123.45", view["amount"])
			require.Equal(t, "order-id", view["id"])
		})
	}
}
