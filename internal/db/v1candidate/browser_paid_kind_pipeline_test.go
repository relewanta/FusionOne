package v1candidate_test

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	apphttp "remnawave-fusion/internal/http"
	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/http/webhook"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/testutil"
)

func TestBrowserNginxPaidKindsCallbackFulfillmentAndSupport(t *testing.T) {
	if os.Getenv("FUSION_P134_BROWSER_FIXTURE") != "owned-disposable" {
		t.Skip("requires owned browser controller")
	}
	kind := os.Getenv("FUSION_P134_KIND")
	f := v1candidate.NewBrowserPaidKindFixture(t, kind)
	legacy := testutil.Postgres(t)
	repo := repository.New(legacy)
	email := "browser-" + kind + "@example.test"
	_, err := legacy.Exec(`INSERT INTO users(id,email,agreements_accepted) VALUES($1,$2,false)`, f.Owner, email)
	require.NoError(t, err)
	cfg := &config.Config{UserDomain: "https://frontend:8080", AdminDomain: "https://frontend:8080", JWTUserSecret: "synthetic-browser-user-key-32bytes-minimum", JWTAdminSecret: "synthetic-browser-admin-key-32bytes-minimum"}
	require.NoError(t, repo.Settings.SetMultiple(t.Context(), map[string]string{"trial_enabled": "false", "terms_url": "https://legal.example.test/terms", "privacy_url": "https://legal.example.test/privacy", "legal_revision": "synthetic-browser-v1"}))
	settings, err := repository.LoadSettings(t.Context(), repo.Settings, cfg)
	require.NoError(t, err)
	sm := state.New(os.Getenv("INTEGRATION_REDIS_ADDR"))
	defer sm.Client().Close()
	require.NoError(t, sm.Client().Ping(t.Context()).Err())
	clock := time.Now().UTC()
	now := func() time.Time { return clock }
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET restore_completed_at=$1 WHERE singleton`, clock.Add(-time.Minute))
	require.NoError(t, err)
	skew := time.Second
	reader, err := v1candidate.NewRestoreSessionReader(f.DB, &skew)
	require.NoError(t, err)
	capture := &browserOTPCapture{}
	otp, err := service.NewRestoreOTP(service.NewAuthService(repo, sm, capture, nil), reader, now)
	require.NoError(t, err)
	services := &service.Services{Onboarding: service.NewOnboardingService(repo, cfg), Support: service.NewSupportService(cfg, repo, nil, now)}
	h := web.NewHandler(cfg, repo, services, nil, nil, sm, nil, nil, nil)
	h, err = h.WithR1RestoreSessions(reader, otp, now)
	require.NoError(t, err)
	h.SetR1PurchaseQuotes(f.Quotes)
	h.SetR1Orders(f.Reads)
	require.NoError(t, h.SetR1Devices(f.Allocator, f.Devices))
	gate, err := middleware.RestoreSessionGate(reader, cfg.JWTAdminSecret, cfg.JWTUserSecret, now)
	require.NoError(t, err)
	hook, e := webhook.NewHandler(nil, nil, nil, nil, nil, nil).WithR1Payments(f.Provider, f.Money)
	require.NoError(t, e)
	callbackRoutes, e := apphttp.R1WebhookRoutes(hook)
	require.NoError(t, e)
	combined := http.NewServeMux()
	combined.Handle("/payment/", callbackRoutes)
	combined.Handle("/", apphttp.R1Routes(cfg, repo, h, &admin.Handler{}))
	routes := gate(combined)
	listener, err := net.Listen("tcp", "0.0.0.0:8081")
	require.NoError(t, err)
	server := &http.Server{Handler: routes, ReadHeaderTimeout: 2 * time.Second}
	defer server.Close()
	go func() { _ = server.Serve(listener) }()
	// Separate controller port; never registers test controls in application ingress.
	controls := http.NewServeMux()
	controls.HandleFunc("GET /otp", func(w http.ResponseWriter, r *http.Request) {
		capture.mu.Lock()
		defer capture.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]string{"code": capture.code})
	})
	controls.HandleFunc("POST /pause", func(w http.ResponseWriter, r *http.Request) {
		if e := f.SetSales("paused"); e != nil {
			http.Error(w, e.Error(), 500)
			return
		}
		w.WriteHeader(204)
	})
	controls.HandleFunc("POST /resume", func(w http.ResponseWriter, r *http.Request) {
		if e := f.SetSales("open"); e != nil {
			http.Error(w, e.Error(), 500)
			return
		}
		w.WriteHeader(204)
	})
	controls.HandleFunc("GET /callback", func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(f.Callback()) })
	controls.HandleFunc("POST /process", func(w http.ResponseWriter, r *http.Request) {
		if e := f.Process(); e != nil {
			http.Error(w, e.Error(), 500)
			return
		}
		w.WriteHeader(204)
	})
	controlListener, err := net.Listen("tcp", "0.0.0.0:8082")
	require.NoError(t, err)
	controlServer := &http.Server{Handler: controls, ReadHeaderTimeout: 2 * time.Second}
	defer controlServer.Close()
	go func() { _ = controlServer.Serve(controlListener) }()
	data, err := json.Marshal(map[string]any{"owner": f.Owner, "offer": f.Offer, "email": email, "version": settings.LegalVersion(), "kind": kind})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile("/tmp/p134-request.json", data, 0600))
	require.NoError(t, os.WriteFile("/tmp/p134-ready", []byte("ready"), 0600))
	deadline := time.NewTimer(90 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-deadline.C:
			t.Fatal("owned browser deadline")
		case <-tick.C:
			if _, e := os.Stat("/tmp/p134-complete"); e != nil {
				continue
			}
			require.EqualValues(t, 1, f.Creates())
			accepted, e := repo.HasLegalAcceptance(t.Context(), uuid.MustParse(f.Owner), settings.LegalVersion())
			require.NoError(t, e)
			require.True(t, accepted)
			var count int
			require.NoError(t, legacy.QueryRow(`SELECT count(*) FROM user_legal_acceptances WHERE user_id=$1`, f.Owner).Scan(&count))
			require.Equal(t, 1, count)
			require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM financial_events`).Scan(&count))
			require.Equal(t, 2, count)
			var grants int
			table := "device_extensions"
			if kind == "bypass_pack" {
				table = "bypass_grants"
			}
			require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM `+table).Scan(&grants))
			require.Equal(t, 1, grants)
			require.NoError(t, legacy.QueryRow(`SELECT count(*) FROM ticket_messages WHERE sender_id=$1`, f.Owner).Scan(&count))
			require.Equal(t, 1, count)
			t.Log("actual paid kind callback/verified lookup/local ledger allocation repeat and paused support/device reads; one new remote create")
			return
		}
	}
}
