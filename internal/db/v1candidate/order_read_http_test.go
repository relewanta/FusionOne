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

type readOwnerRepository struct{ repository.UserRepository }

func (readOwnerRepository) GetByID(_ context.Context, id uuid.UUID) (*repository.User, error) {
	return &repository.User{ID: id}, nil
}
func TestOrderReadsSQLHTTPSecondDeviceOwnerAndNoLegacyHistory(t *testing.T) {
	db, reads, owner, order := v1candidate.OrderReadAdapterFixture(t)
	repo := repository.New(db)
	repo.User = readOwnerRepository{}
	handler := web.NewHandler(nil, repo, nil, nil, nil, nil, nil, nil, nil)
	handler.SetR1Orders(reads)
	fetch := func(who, path string) map[string]any {
		req := httptest.NewRequest("GET", path, nil)
		req.SetPathValue("id", order)
		if who != "" {
			req = req.WithContext(context.WithValue(req.Context(), middleware.UserClaimsContextKey, &auth.UserClaims{UserID: uuid.MustParse(who)}))
		}
		response := httptest.NewRecorder()
		handler.HandleR1Order(response, req)
		if who == "" {
			require.Equal(t, 401, response.Code)
			return nil
		}
		if who != owner {
			require.Equal(t, 404, response.Code)
			return nil
		}
		require.Equal(t, 200, response.Code)
		require.Contains(t, response.Header().Get("Cache-Control"), "no-store")
		var data map[string]any
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &data))
		return data
	}
	first := fetch(owner, "/api/user/orders/"+order)
	second := fetch(owner, "/api/user/orders/"+order)
	require.Equal(t, first, second)
	require.Equal(t, order, first["id"])
	require.NotNil(t, first["purchased"])
	fetch("00000000-0000-0000-0000-000000000002", "/api/user/orders/"+order)
	fetch("", "/api/user/orders/"+order)
}
