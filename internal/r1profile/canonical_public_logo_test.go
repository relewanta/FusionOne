package r1profile

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/repository"
)

type canonicalMemorySettings map[string]string

func (s canonicalMemorySettings) Get(_ context.Context, key string) (string, error) {
	return s[key], nil
}
func (s canonicalMemorySettings) GetAll(context.Context) (map[string]string, error) {
	copy := make(map[string]string, len(s))
	for key, value := range s {
		copy[key] = value
	}
	return copy, nil
}
func (s canonicalMemorySettings) Set(_ context.Context, key, value string) error {
	s[key] = value
	return nil
}
func (s canonicalMemorySettings) SetMultiple(_ context.Context, values map[string]string) error {
	for key, value := range values {
		s[key] = value
	}
	return nil
}

type canonicalLogoSessionSource struct{ policy auth.RestoreSessionPolicy }

func (s canonicalLogoSessionSource) ReadSessionPolicy(context.Context) (auth.RestoreSessionPolicy, error) {
	return s.policy, nil
}

func (s canonicalLogoSessionSource) WithCurrentEpoch(ctx context.Context, epoch string, now time.Time, apply func(context.Context) error) error {
	if s.policy.Available(now) != nil || s.policy.Epoch != epoch {
		return auth.ErrRestoreSession
	}
	return apply(ctx)
}

func TestCanonicalIngressServesPublicLogoThroughExistingHandler(t *testing.T) {
	now := time.Now().UTC()
	cfg := &config.Config{JWTAdminSecret: strings.Repeat("a", 40), JWTUserSecret: strings.Repeat("u", 40)}
	source := canonicalLogoSessionSource{policy: auth.RestoreSessionPolicy{
		Epoch: "f157b042-dedf-43b9-815c-a408485be4c0", CompletedAt: now.Add(-time.Minute),
		ClockSkewKnown: true,
	}}
	ingress := &CanonicalIngress{
		c:             CanonicalAuthConfig{Config: cfg, Now: func() time.Time { return now }},
		sessionSource: source,
		publicWeb:     web.NewHandler(cfg, nil, nil, nil, nil, nil, nil, nil, nil),
		initialSetup:  true,
	}
	w := httptest.NewRecorder()
	ingress.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/logo.png", nil))
	require.Equal(t, 200, w.Code)
	require.NotEmpty(t, w.Body.Bytes())
	require.Contains(t, []string{"image/png", "image/svg+xml"}, w.Header().Get("Content-Type"))
}

func TestCanonicalIngressRegistersIndependentAdminPWAMetadataAndIcons(t *testing.T) {
	now := time.Now().UTC()
	cfg := &config.Config{JWTAdminSecret: strings.Repeat("a", 40), JWTUserSecret: strings.Repeat("u", 40)}
	source := canonicalLogoSessionSource{policy: auth.RestoreSessionPolicy{Epoch: "f157b042-dedf-43b9-815c-a408485be4c0", CompletedAt: now.Add(-time.Minute), ClockSkewKnown: true}}
	ingress := &CanonicalIngress{
		c:             CanonicalAuthConfig{Config: cfg, Now: func() time.Time { return now }},
		sessionSource: source,
		publicWeb:     web.NewHandler(cfg, nil, nil, nil, nil, nil, nil, nil, nil),
		initialSetup:  true,
	}
	manifest := httptest.NewRecorder()
	ingress.Handler().ServeHTTP(manifest, httptest.NewRequest("GET", "/api/web/pwa/manifest?app=admin&theme=dark", nil))
	require.Equal(t, 200, manifest.Code)
	require.Contains(t, manifest.Body.String(), `"start_url":"/admin"`)
	require.Contains(t, manifest.Body.String(), `"scope":"/admin"`)
	icon := httptest.NewRecorder()
	ingress.Handler().ServeHTTP(icon, httptest.NewRequest("GET", "/api/web/pwa/icon?app=admin&size=192&purpose=maskable", nil))
	require.Equal(t, 200, icon.Code)
	require.Equal(t, "image/png", icon.Header().Get("Content-Type"))
}

func TestCanonicalIngressRoutesVPNClientRedirectsThroughExistingHandler(t *testing.T) {
	now := time.Now().UTC()
	cfg := &config.Config{JWTAdminSecret: strings.Repeat("a", 40), JWTUserSecret: strings.Repeat("u", 40)}
	source := canonicalLogoSessionSource{policy: auth.RestoreSessionPolicy{Epoch: "f157b042-dedf-43b9-815c-a408485be4c0", CompletedAt: now.Add(-time.Minute), ClockSkewKnown: true}}
	settings := canonicalMemorySettings{"app_name": "VPN", "vpn_apps": `[{"id":"happ","scheme":"happ://add/","encrypted_links":false}]`}
	repo := &repository.Repository{Settings: settings}
	ingress := &CanonicalIngress{
		c:             CanonicalAuthConfig{Config: cfg, Now: func() time.Time { return now }},
		sessionSource: source,
		publicWeb:     web.NewHandler(cfg, repo, nil, nil, nil, nil, nil, nil, nil),
		initialSetup:  true,
	}
	handler := ingress.Handler()

	redirect := httptest.NewRecorder()
	handler.ServeHTTP(redirect, httptest.NewRequest("GET", "/api/redirect?app=happ&url=https%3A%2F%2Fuser.example.test%2Fapi%2Fsub%2Fopaque-token", nil))
	require.Equal(t, 200, redirect.Code, redirect.Body.String())
	require.Contains(t, redirect.Body.String(), "happ://add/https://user.example.test/api/sub/opaque-token")
	require.Equal(t, "no-referrer", redirect.Header().Get("Referrer-Policy"))

	script := httptest.NewRecorder()
	handler.ServeHTTP(script, httptest.NewRequest("GET", "/api/redirect-script.js", nil))
	require.Equal(t, 200, script.Code, script.Body.String())
	require.Equal(t, "application/javascript; charset=utf-8", script.Header().Get("Content-Type"))
}
