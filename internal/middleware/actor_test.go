package middleware

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/repository"
	"testing"
)

type changingActorStore struct {
	repository.AdminUserRepository
	current *repository.AdminUser
}

func (s *changingActorStore) GetByID(context.Context, int) (*repository.AdminUser, error) {
	if s.current == nil {
		return nil, sql.ErrNoRows
	}
	return s.current, nil
}
func TestAdapterActorUsesFreshRole(t *testing.T) {
	secret := "fixture-actor-jwt-secret"
	token, err := auth.GenerateJWT(secret, 7, "fixture", "admin")
	if err != nil {
		t.Fatal(err)
	}
	store := &changingActorStore{current: &repository.AdminUser{ID: 7, Login: "fixture", Role: "moderator"}}
	calls := 0
	handler := AdminAuth(secret, func(w http.ResponseWriter, r *http.Request) {
		p := actor.FromContext(r.Context())
		if p.Kind != actor.Staff || p.Channel != actor.HTTP || p.ID != "7" || p.Role != "moderator" || p.Authorize(actor.Owner, "") == nil {
			t.Fatal("stale privilege", p)
		}
		calls++
		w.WriteHeader(204)
	}, store)
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest("GET", "/api/admin/support/tickets", nil)
		req.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if i == 0 && res.Code != 204 {
			t.Fatal(res.Code)
		}
		if i == 1 && res.Code != 401 {
			t.Fatal("removed member accepted", res.Code)
		}
		store.current = nil
	}
	if calls != 1 {
		t.Fatal("unauthorized use case executed", calls)
	}
}
