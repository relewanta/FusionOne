package v1candidate_test

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"remnawave-fusion/internal/auth"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"testing"
)

func TestPurchaseQuotesSQLHTTPRejectsMoneyOwnerAndMissingBinding(t *testing.T) {
	db, quotes, owner, offer, revision := v1candidate.PurchaseQuoteAdapterFixture(t)
	repo := repository.New(db)
	repo.User = readOwnerRepository{}
	h := web.NewHandler(nil, repo, nil, nil, nil, nil, nil, nil, nil)
	selection := orderdto.Request{SchemaVersion: 1, OwnerRef: owner, Kind: "ordinary_period", ProductRef: offer, Quantity: 3, Currency: "RUB", Revision: revision}
	raw, err := json.Marshal(selection)
	require.NoError(t, err)
	send := func(body []byte, who, channel string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/user/orders/quote", bytes.NewReader(body))
		req.Header.Set("X-Fusion-Channel", channel)
		if who != "" {
			req = req.WithContext(context.WithValue(req.Context(), middleware.UserClaimsContextKey, &auth.UserClaims{UserID: uuid.MustParse(who)}))
		}
		w := httptest.NewRecorder()
		h.HandleR1Quote(w, req)
		return w
	}
	require.Equal(t, 503, send(raw, owner, "web").Code)
	h.SetR1PurchaseQuotes(quotes)
	require.Equal(t, 401, send(raw, "", "web").Code)
	for _, field := range []string{`"amount_minor":1`, `"rounding_policy":"floor"`, `"quantity":9`} {
		body := append(append([]byte{}, raw[:len(raw)-1]...), []byte(","+field+"}")...)
		require.Equal(t, 400, send(body, owner, "web").Code)
	}
	denied := send(raw, "00000000-0000-0000-0000-000000000002", "web")
	require.Equal(t, 403, denied.Code)
	require.Contains(t, denied.Body.String(), `"error_code":"owner_mismatch"`)
	first := send(raw, owner, "web")
	require.Equal(t, 201, first.Code, first.Body.String())
	require.Contains(t, first.Header().Get("Cache-Control"), "no-store")
	second := send(raw, owner, "miniapp")
	require.Equal(t, 201, second.Code, second.Body.String())
	var a, b orderdto.ReadView
	require.NoError(t, json.Unmarshal(first.Body.Bytes(), &a))
	require.NoError(t, json.Unmarshal(second.Body.Bytes(), &b))
	require.Equal(t, a.Purchased, b.Purchased)
	require.Equal(t, a.AmountMinor, b.AmountMinor)
}
