package v1candidate_test

import (
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"net"
	"net/http"
	"os"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/entitlement"
	apphttp "remnawave-fusion/internal/http"
	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/testutil"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBrowserNginxCanonicalFeedPauseCacheAndMissingHalf(t *testing.T) {
	if os.Getenv("FUSION_P136_BROWSER_FIXTURE") != "owned-disposable" {
		t.Skip("requires owned browser controller")
	}
	f := v1candidate.NewBrowserFeedFixture(t)
	legacy := testutil.Postgres(t)
	repo := repository.New(legacy)
	_, e := legacy.Exec(`INSERT INTO users(id) VALUES($1)`, f.Owner)
	require.NoError(t, e)
	token := strings.Repeat("c", 64)
	_, e = repo.Bypass.EnsureSubscriptionToken(t.Context(), uuid.MustParse(f.Owner), token)
	require.NoError(t, e)
	var unavailable atomic.Bool
	var fetches atomic.Int32
	upstream := &http.Server{ReadHeaderTimeout: 2 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches.Add(1)
		if r.URL.Path == "/sub/bypass" && unavailable.Load() {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		if r.URL.Path == "/sub/bypass" {
			w.Write([]byte("vless://bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb@bypass.example.test:443#Bypass\n"))
		} else {
			w.Write([]byte("vless://aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa@direct.example.test:443#Direct\n"))
		}
	})}
	listener, e := net.Listen("tcp", "127.0.0.1:8083")
	require.NoError(t, e)
	defer upstream.Close()
	go func() { _ = upstream.ServeTLS(listener, "/tmp/local-ca.pem", "/tmp/local-key.pem") }()
	cfg := &config.Config{SubBaseURL: "https://127.0.0.1:8083/sub", UserDomain: "https://frontend:8080", JWTUserSecret: strings.Repeat("u", 40), JWTAdminSecret: strings.Repeat("a", 40)}
	feed, e := service.NewUnifiedSubscriptionService(repo, cfg).WithR1Feed(f.Queue, repo.Bypass, func(_ context.Context, id entitlement.FeedIdentity) (string, error) {
		return cfg.SubBaseURL + "/" + id.Mode, nil
	}, f.Now)
	require.NoError(t, e)
	services := &service.Services{Subscription: feed}
	h := web.NewHandler(cfg, repo, services, nil, nil, nil, nil, nil, nil)
	skew := time.Second
	reader, e := v1candidate.NewRestoreSessionReader(f.DB, &skew)
	require.NoError(t, e)
	gate, e := middleware.RestoreSessionGate(reader, cfg.JWTAdminSecret, cfg.JWTUserSecret, f.Now)
	require.NoError(t, e)
	server := &http.Server{ReadHeaderTimeout: 2 * time.Second, Handler: gate(apphttp.R1Routes(cfg, repo, h, &admin.Handler{}))}
	defer server.Close()
	ingress, e := net.Listen("tcp", "0.0.0.0:8081")
	require.NoError(t, e)
	go func() { _ = server.Serve(ingress) }()
	controls := http.NewServeMux()
	mutations := map[string]func() error{"pause": f.Pause, "retire": f.Retire, "hold": f.Hold, "unavailable": func() error { unavailable.Store(true); return nil }, "rotate": func() error {
		_, e := legacy.Exec(`UPDATE combined_subscriptions SET token=$1 WHERE user_id=$2`, strings.Repeat("d", 64), f.Owner)
		return e
	}}
	for name, change := range mutations {
		controls.HandleFunc("POST /"+name, func(w http.ResponseWriter, r *http.Request) {
			if e := change(); e != nil {
				http.Error(w, e.Error(), 500)
				return
			}
			w.WriteHeader(204)
		})
	}
	controlServer := &http.Server{Handler: controls, ReadHeaderTimeout: 2 * time.Second}
	defer controlServer.Close()
	controlListener, e := net.Listen("tcp", "0.0.0.0:8082")
	require.NoError(t, e)
	go func() { _ = controlServer.Serve(controlListener) }()
	data, e := json.Marshal(map[string]string{"token": token})
	require.NoError(t, e)
	require.NoError(t, os.WriteFile("/tmp/p136-request.json", data, 0600))
	require.NoError(t, os.WriteFile("/tmp/p136-ready", []byte("ready"), 0600))
	timer := time.NewTimer(90 * time.Second)
	defer timer.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-timer.C:
			t.Fatal("owned browser deadline")
		case <-tick.C:
			if _, e := os.Stat("/tmp/p136-complete"); e != nil {
				continue
			}
			require.GreaterOrEqual(t, fetches.Load(), int32(6))
			t.Log("actual combined feed, SQL token ownership, primary rights/proof recheck and cache denial while paused")
			return
		}
	}
}
