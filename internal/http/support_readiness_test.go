package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/testutil"
)

func TestSupportReadinessSQLSignedInWithoutLegalOrPaymentServices(t *testing.T) {
	db := testutil.Postgres(t)
	repo := repository.New(db)
	owner := uuid.New()
	_, err := db.Exec(`INSERT INTO users(id,agreements_accepted) VALUES($1,false)`, owner)
	require.NoError(t, err)
	require.NoError(t, repo.Settings.SetMultiple(context.Background(), map[string]string{"terms_url": "", "privacy_url": "", "rules_url": ""}))
	cfg := &config.Config{JWTUserSecret: "fixture-support-readiness-only"}
	h := web.NewHandler(cfg, repo, nil, nil, nil, nil, nil, nil, nil)
	mux := http.NewServeMux()
	registerWebRoutes(mux, h, cfg)
	token, err := auth.GenerateUserJWT(cfg.JWTUserSecret, owner, "")
	require.NoError(t, err)
	send := func(method, path string, signed bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		r.Header.Set("Content-Type", "application/json")
		if signed {
			r.AddCookie(&http.Cookie{Name: "user_token", Value: token})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"/api/user/support/messages", "/api/user/support/state"} {
		require.Equal(t, 401, send("GET", path, false).Code)
		got := send("GET", path, true)
		require.Equal(t, 200, got.Code, got.Body.String())
		require.Contains(t, got.Header().Get("Cache-Control"), "no-store")
	}
	require.Contains(t, []int{403, 503}, send("POST", "/api/user/pay", true).Code, "purchase stays closed; support is independently reachable")
}
