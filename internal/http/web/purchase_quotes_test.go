package web

import (
	"testing"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/payment"
)

func TestOrderPayErrorExplainsSafeNoSendPrerequisites(t *testing.T) {
	status, code := orderPayError(payment.ErrCustomerEmailRequired)
	require.Equal(t, 409, status)
	require.Equal(t, "verified_email_required", code)

	status, code = orderPayError(v1candidate.ErrCheckoutNotSent)
	require.Equal(t, 409, status)
	require.Equal(t, "payment_not_sent", code)

	status, code = orderPayError(orderdraft.ErrExpired)
	require.Equal(t, 409, status)
	require.Equal(t, "selection_changed", code)
}
