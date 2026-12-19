package http

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/testutil"
)

func TestDeviceDecreaseHTTPRealRouteConsentAndSQL(t *testing.T) {
	f := testutil.R1PaidDevices(t, v1candidate.InstallFresh)
	legacy := testutil.Postgres(t)
	repo := repository.New(legacy)
	ctx := context.Background()
	cfg := &config.Config{JWTUserSecret: "synthetic-route-secret-only"}
	_, err := legacy.Exec(`INSERT INTO users(id) VALUES($1)`, f.Owner)
	require.NoError(t, err)
	require.NoError(t, repo.Settings.SetMultiple(ctx, map[string]string{"terms_url": "https://example.test/terms", "privacy_url": "https://example.test/privacy", "legal_revision": "fixture"}))
	h := web.NewHandler(cfg, repo, nil, nil, nil, nil, nil, nil, nil)
	allocator, err := v1candidate.NewPeriodAllocator(ctx, f.DB, func() time.Time { return *f.Now }, nil, nil)
	require.NoError(t, err)
	h.SetR1Periods(allocator)
	mux := http.NewServeMux()
	registerWebRoutes(mux, h, cfg)
	token, err := auth.GenerateUserJWT(cfg.JWTUserSecret, uuid.MustParse(f.Owner), "")
	require.NoError(t, err)
	send := func(method string, payload []byte, signed bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/user/devices/cancel", bytes.NewReader(payload))
		if signed {
			r.AddCookie(&http.Cookie{Name: "user_token", Value: token})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	require.Equal(t, 401, send("POST", []byte(`{}`), false).Code, "registered POST is authenticated, not405")
	require.Equal(t, 403, send("POST", []byte(`{}`), true).Code, "consent still required")
	settings, err := repository.LoadSettings(ctx, repo.Settings, cfg)
	require.NoError(t, err)
	require.NoError(t, repo.RecordLegalAcceptance(ctx, uuid.MustParse(f.Owner), settings.LegalVersion(), "web", map[string]string{}, 0, 0, 0))
	response := send("GET", nil, true)
	require.Equal(t, 200, response.Code, response.Body.String())
	var v v1candidate.DeviceDecreaseView
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &v))
	command := v1candidate.DeviceDecreaseCommand{CommandID: uuid.NewString(), PeriodID: v.PeriodID, PeriodRevision: v.PeriodRevision, AnchorVersion: v.AnchorVersion, TargetLimit: 3, RegistryHash: v.RegistryHash, KeepDevices: []string{v.Devices[0].ID, v.Devices[1].ID, v.Devices[2].ID}}
	raw, err := json.Marshal(command)
	require.NoError(t, err)
	response = send("POST", raw, true)
	require.Equal(t, 200, response.Code, response.Body.String())
	require.Contains(t, response.Header().Get("Cache-Control"), "no-store")
	repeat := send("POST", raw, true)
	require.Equal(t, 200, repeat.Code)
	require.Equal(t, response.Body.String(), repeat.Body.String())
	current, err := allocator.ReadTerms(ctx, f.Owner)
	require.NoError(t, err)
	require.EqualValues(t, 10, current.Devices)
	require.Equal(t, 400, send("POST", []byte(`{"target_limit":3,"target_limit":4}`), true).Code)
	h.SetR1Periods(nil)
	require.Equal(t, 503, send("POST", raw, true).Code, "no legacy setter fallback")
}
