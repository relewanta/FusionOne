package v1candidate_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"golang.org/x/crypto/bcrypt"
	"net"
	"net/http"
	"os"
	"remnawave-fusion/internal/domain/actor"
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

func TestBrowserNginxOwnerPauseConcurrentCreateAndCurrentRole(t *testing.T) {
	if os.Getenv("FUSION_P135_BROWSER_FIXTURE") != "owned-disposable" {
		t.Skip("requires owned browser controller")
	}
	kind := os.Getenv("FUSION_P135_KIND")
	f := v1candidate.NewBrowserPaidKindFixture(t, kind)
	entered, release := v1candidate.BlockBrowserCreate(t, &f)
	defer release()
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
	clock := time.Now().UTC().Truncate(time.Microsecond)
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
	hash, e := bcrypt.GenerateFromPassword([]byte("synthetic-owner-password"), bcrypt.MinCost)
	require.NoError(t, e)
	_, e = legacy.Exec(`INSERT INTO admin_users(login,password_hash,role,name) VALUES('browser-owner',$1,'admin','fixture owner'),('browser-moderator',$1,'moderator','fixture moderator')`, string(hash))
	require.NoError(t, e)
	sales, e := v1candidate.NewSalesStore(f.DB, now, &browserOwnerAuthority{now: now})
	require.NoError(t, e)
	operations, e := v1candidate.NewOwnerOperations(f.Reads, sales)
	require.NoError(t, e)
	ah, e := admin.NewHandler(cfg, repo, services, nil, sm, nil).WithR1RestoreSessions(reader, now)
	require.NoError(t, e)
	ah, e = ah.WithR1Operations(operations)
	require.NoError(t, e)
	combined := http.NewServeMux()
	combined.Handle("/payment/", callbackRoutes)
	combined.Handle("/", apphttp.R1Routes(cfg, repo, h, ah))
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
	controls.HandleFunc("GET /entered", func(w http.ResponseWriter, r *http.Request) {
		if e := entered(r.Context()); e != nil {
			http.Error(w, e.Error(), 500)
			return
		}
		w.WriteHeader(204)
	})
	controls.HandleFunc("POST /release", func(w http.ResponseWriter, r *http.Request) { release(); w.WriteHeader(204) })
	controls.HandleFunc("POST /demote", func(w http.ResponseWriter, r *http.Request) {
		_, e := legacy.Exec(`UPDATE admin_users SET role='moderator' WHERE login='browser-owner'`)
		if e != nil {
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
	require.NoError(t, os.WriteFile("/tmp/p135-request.json", data, 0600))
	require.NoError(t, os.WriteFile("/tmp/p135-ready", []byte("ready"), 0600))
	deadline := time.NewTimer(90 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-deadline.C:
			t.Fatal("owned browser deadline")
		case <-tick.C:
			if _, e := os.Stat("/tmp/p135-complete"); e != nil {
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
			if kind == "ordinary_period" {
				table = "access_periods"
			}
			if kind == "bypass_pack" {
				table = "bypass_grants"
			}
			require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM `+table).Scan(&grants))
			if kind == "ordinary_period" {
				require.Equal(t, 2, grants)
			} else {
				require.Equal(t, 1, grants)
			}
			require.NoError(t, legacy.QueryRow(`SELECT count(*) FROM ticket_messages WHERE sender_id=$1`, f.Owner).Scan(&count))
			require.Equal(t, 1, count)
			t.Log("real owner router pause while external create waits; concurrent retry one remote create; current role revocation denied")
			return
		}
	}
}

// Explicit local session/resume authority; role is authenticated/reloaded by
// actual AdminAuth on every request. This is not production safety attestation.
type browserOwnerAuthority struct{ now func() time.Time }

func (a *browserOwnerAuthority) AuthorizeSales(_ context.Context, _ *sql.Tx, p actor.Principal, _ time.Time) error {
	now := a.now() // Auth clock is explicit; monetary fixture time is independently frozen in2028.
	digest, issued, expires, present := p.StaffSessionProof()
	if !present || len(digest) != 64 || issued.After(now) || !expires.After(now) {
		return actor.ErrForbidden
	}
	return p.Authorize(actor.Owner, "")
}
func (*browserOwnerAuthority) VerifySalesResume(context.Context, *sql.Tx, string, time.Time) error {
	return nil
}
