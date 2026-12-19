package web

import (
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/testutil"
	"strings"
	"testing"
)

func TestConsentGuardAndAcceptance(t *testing.T) {
	db := testutil.Postgres(t)
	repo := repository.New(db)
	cfg := &config.Config{TrialDays: 3}
	ctx := context.Background()
	require.NoError(t, repo.Settings.SetMultiple(ctx, map[string]string{"terms_url": "https://example.test/terms", "privacy_url": "https://example.test/privacy", "trial_enabled": "true", "trial_days": "3", "trial_devices": "2"}))
	id := uuid.New()
	_, err := db.Exec(`INSERT INTO users(id,subscription_url) VALUES($1,'https://example.test/private-subscription')`, id)
	require.NoError(t, err)
	h := &Handler{repo: repo, cfg: cfg, services: &service.Services{Onboarding: service.NewOnboardingService(repo, cfg), User: service.NewUserService(cfg, repo, nil)}}
	request := func(method, path, body string) *http.Request {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		return r.WithContext(context.WithValue(r.Context(), middleware.UserClaimsContextKey, &auth.UserClaims{UserID: id}))
	}
	calls := 0
	guarded := h.RequireAgreements(func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(204) })
	rec := httptest.NewRecorder()
	guarded(rec, request("POST", "/api/user/pay", ""))
	require.Equal(t, 403, rec.Code)
	require.Contains(t, rec.Body.String(), "agreements_required")
	require.Zero(t, calls)
	rec = httptest.NewRecorder()
	h.HandleGetMe(rec, request("GET", "/api/user/me", ""))
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.NotContains(t, rec.Body.String(), "private-subscription")
	settings, err := repository.LoadSettings(ctx, repo.Settings, cfg)
	require.NoError(t, err)
	rec = httptest.NewRecorder()
	h.HandleAcceptAgreements(rec, request("POST", "/api/user/agreements/accept", `{"version":"old","source":"web"}`))
	require.Equal(t, 409, rec.Code)
	payload, _ := json.Marshal(map[string]string{"version": settings.LegalVersion(), "source": "miniapp"})
	for i := 0; i < 2; i++ {
		rec = httptest.NewRecorder()
		h.HandleAcceptAgreements(rec, request("POST", "/api/user/agreements/accept", string(payload)))
		require.Equal(t, 200, rec.Code, rec.Body.String())
		require.Contains(t, rec.Body.String(), `"trial_pending":true`)
	}
	rec = httptest.NewRecorder()
	guarded(rec, request("POST", "/api/user/pay", ""))
	require.Equal(t, 204, rec.Code)
	require.Equal(t, 1, calls)
	// Even a locally committed future expiry is not advertised while panel activation is pending.
	_, err = db.Exec(`UPDATE users SET expire_at=NOW()+INTERVAL '3 days' WHERE id=$1`, id)
	require.NoError(t, err)
	rec = httptest.NewRecorder()
	h.HandleGetMe(rec, request("GET", "/api/user/me", ""))
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"has_active_vpn":false`)
	require.Contains(t, rec.Body.String(), `"trial_status":"pending"`)
	require.NotContains(t, rec.Body.String(), "private-subscription")
	require.NoError(t, repo.FailInitialBenefit(ctx, id, "Панель недоступна", "activation"))
	rec = httptest.NewRecorder()
	h.HandleGetMe(rec, request("GET", "/api/user/me", ""))
	require.Contains(t, rec.Body.String(), `"trial_status":"retrying"`)
	require.NotContains(t, rec.Body.String(), "Панель недоступна", "internal activation errors are not exposed")
	require.NoError(t, repo.Settings.Set(ctx, "legal_revision", "next"))
	rec = httptest.NewRecorder()
	guarded(rec, request("POST", "/api/user/pay", ""))
	require.Equal(t, 403, rec.Code)
	require.Equal(t, 1, calls)
	rec = httptest.NewRecorder()
	guarded(rec, httptest.NewRequest("POST", "/api/user/pay", nil))
	require.Equal(t, 401, rec.Code)
}
