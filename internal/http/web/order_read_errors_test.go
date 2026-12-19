package web

import (
	"encoding/json"
	"fmt"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/domain/billing"
	"testing"
)

func TestR1OrderDeviceCapIsClientRejection(t *testing.T) {
	for _, err := range []error{billing.Code("device_cap_exceeded"), fmt.Errorf("quote: %w", billing.Code("device_cap_exceeded"))} {
		w := httptest.NewRecorder()
		orderReadError(w, err)
		require.Equal(t, 400, w.Code)
		require.Contains(t, w.Body.String(), `"code":"device_cap_exceeded"`)
	}
	w := httptest.NewRecorder()
	orderReadError(w, fmt.Errorf("unknown DB failure"))
	require.Equal(t, 503, w.Code)
}

func TestR1OrderBelowProviderMinimumIsClientRejection(t *testing.T) {
	for _, err := range []error{billing.Code("below_psp_minimum"), fmt.Errorf("quote: %w", billing.Code("below_psp_minimum"))} {
		w := httptest.NewRecorder()
		orderReadError(w, err)
		require.Equal(t, 400, w.Code)
		require.Contains(t, w.Body.String(), `"code":"below_psp_minimum"`)
		require.NotContains(t, w.Body.String(), `"code":"order_read_unavailable"`)
	}
}

func TestR1OrderWireRejectionsUseSharedErrorContract(t *testing.T) {
	valid := orderdto.Request{SchemaVersion: 1, OwnerRef: "fixture-owner", Kind: "ordinary_period", ProductRef: "10000000-0000-0000-0000-000000000001", Quantity: 1, Currency: "RUB", Revision: 1}
	for _, scenario := range []struct {
		code   string
		status int
		mutate func(*orderdto.Request)
	}{
		{"unsupported_version", 400, func(r *orderdto.Request) { r.SchemaVersion = 2 }},
		{"owner_mismatch", 403, func(r *orderdto.Request) { r.OwnerRef = "foreign" }},
		{"currency_unsupported", 400, func(r *orderdto.Request) { r.Currency = "USD" }},
		{"revision_invalid", 400, func(r *orderdto.Request) { r.Revision = orderdto.MaxSafeMinor + 1 }},
		{"selection_invalid", 400, func(r *orderdto.Request) { r.Kind = "bypass:" + r.ProductRef }},
		{"selection_invalid", 400, func(r *orderdto.Request) { r.ProductRef += "|4" }},
	} {
		t.Run(scenario.code, func(t *testing.T) {
			request := valid
			scenario.mutate(&request)
			raw, err := json.Marshal(request)
			require.NoError(t, err)
			_, err = orderdto.DecodeRequest(raw, orderdto.Context{Owner: valid.OwnerRef})
			require.EqualError(t, err, scenario.code)
			w := httptest.NewRecorder()
			orderReadError(w, fmt.Errorf("quote: %w", err))
			require.Equal(t, scenario.status, w.Code)
			failure, err := orderdto.DecodeError(w.Body.Bytes())
			require.NoError(t, err)
			require.Equal(t, scenario.code, failure.ErrorCode)
			require.Equal(t, failure.ErrorCode, failure.Code)
		})
	}
	w := httptest.NewRecorder()
	orderReadError(w, orderdto.Code("private_internal_failure"))
	require.Equal(t, 503, w.Code)
	require.NotContains(t, w.Body.String(), "private_internal_failure")
}
