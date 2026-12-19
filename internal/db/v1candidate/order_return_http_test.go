package v1candidate_test

import (
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"testing"
)

func TestOrderReturnSQLHTTPFixedRouteChannelAndOwner(t *testing.T) {
	db, quotes, reads, owner, order, hash, observed := v1candidate.OrderReturnAdapterFixture(t)
	repo := repository.New(db)
	repo.User = readOwnerRepository{}
	h := web.NewHandler(nil, repo, nil, nil, nil, nil, nil, nil, nil)
	h.SetR1PurchaseQuotes(quotes)
	h.SetR1Orders(reads)
	req := httptest.NewRequest("POST", "https://evil.example.test/api/user/orders/"+order+"/pay?return=https://evil.example.test", nil)
	req.SetPathValue("id", order)
	req.Header.Set("If-Match", hash)
	req.Header.Set("X-Forwarded-Host", "evil.example.test")
	req.Header.Set("X-Fusion-Channel", "miniapp")
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserClaimsContextKey, &auth.UserClaims{UserID: uuid.MustParse(owner)}))
	w := httptest.NewRecorder()
	h.HandleR1OrderPay(w, req)
	require.Equal(t, 200, w.Code, w.Body.String())
	count, success, failed := observed()
	require.EqualValues(t, 1, count)
	require.Equal(t, "https://account.example.test/orders/"+order, success)
	require.Equal(t, success, failed)
	for _, who := range []string{owner, "00000000-0000-0000-0000-000000000002", ""} {
		request := httptest.NewRequest("GET", "/api/user/orders/"+order, nil)
		request.SetPathValue("id", order)
		if who != "" {
			request = request.WithContext(context.WithValue(request.Context(), middleware.UserClaimsContextKey, &auth.UserClaims{UserID: uuid.MustParse(who)}))
		}
		response := httptest.NewRecorder()
		h.HandleR1Order(response, request)
		if who == "" {
			require.Equal(t, 401, response.Code)
			continue
		}
		if who != owner {
			require.Equal(t, 404, response.Code)
			continue
		}
		require.Equal(t, 200, response.Code)
		var view map[string]any
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &view))
		require.Equal(t, "web", view["purchase_channel"], "pay metadata cannot override saved creation channel")
		require.Equal(t, order, view["id"])
	}
}
