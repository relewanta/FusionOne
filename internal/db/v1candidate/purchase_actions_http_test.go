package v1candidate_test

import (
	"bytes"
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
	"strings"
	"testing"
)

func TestPurchaseActionsSQLHTTPOwnerHashBodyAndCrossSessionResume(t *testing.T) {
	db, quotes, owner, order, hash, creates := v1candidate.PurchaseActionAdapterFixture(t)
	repo := repository.New(db)
	repo.User = readOwnerRepository{}
	h := web.NewHandler(nil, repo, nil, nil, nil, nil, nil, nil, nil)
	h.SetR1PurchaseQuotes(quotes)
	post := func(who, digest, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/user/orders/"+order+"/pay", bytes.NewBufferString(body))
		req.SetPathValue("id", order)
		req.Header.Set("If-Match", digest)
		if who != "" {
			req = req.WithContext(context.WithValue(req.Context(), middleware.UserClaimsContextKey, &auth.UserClaims{UserID: uuid.MustParse(who)}))
		}
		w := httptest.NewRecorder()
		h.HandleR1OrderPay(w, req)
		return w
	}
	require.Equal(t, 401, post("", hash, "").Code)
	require.Equal(t, 400, post(owner, hash, `{"amount_minor":1}`).Code)
	require.Equal(t, 409, post(owner, strings.Repeat("f", 64), "").Code)
	require.GreaterOrEqual(t, post("00000000-0000-0000-0000-000000000002", hash, "").Code, 400)
	require.Zero(t, creates())
	first := post(owner, hash, "")
	require.Equal(t, 200, first.Code, first.Body.String())
	require.Contains(t, first.Header().Get("Cache-Control"), "no-store")
	second := post(owner, hash, "")
	require.Equal(t, 200, second.Code, second.Body.String())
	var a, b map[string]any
	require.NoError(t, json.Unmarshal(first.Body.Bytes(), &a))
	require.NoError(t, json.Unmarshal(second.Body.Bytes(), &b))
	require.Equal(t, a, b)
	require.Equal(t, "pending", a["status"])
	require.NotEmpty(t, a["payment_url"])
	require.EqualValues(t, 1, creates())
}
