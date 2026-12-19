package v1candidate_test

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	apphttp "remnawave-fusion/internal/http"
	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/http/webhook"
	"remnawave-fusion/internal/repository"
)

// Explicit disposable controller fixture; never registered in the application.
// Browser requests use the shipped route table and real SQL repositories.
func TestBrowserNginxCanonicalCallbackAndImportPipeline(t *testing.T) {
	if os.Getenv("FUSION_P132_BROWSER_FIXTURE") != "owned-disposable" {
		t.Skip("requires owned browser controller")
	}
	db, money, provider, request := v1candidate.CanonicalWebhookHTTPFixture(t)
	_, err := db.Exec(`CREATE TABLE settings(key text PRIMARY KEY,value text NOT NULL); INSERT INTO settings VALUES('vpn_apps','[{"id":"happ","scheme":"happ://add/","encrypted_links":false}]'),('app_name','SYNTHETIC browser fixture')`)
	require.NoError(t, err)
	cfg := &config.Config{}
	repo := repository.New(db)
	wh := web.NewHandler(cfg, repo, nil, nil, nil, nil, nil, nil, nil)
	actualWeb := apphttp.R1Routes(cfg, repo, wh, &admin.Handler{})
	hook, err := webhook.NewHandler(nil, nil, nil, nil, nil, nil).WithR1Payments(provider, money)
	require.NoError(t, err)
	callbacks, err := apphttp.R1WebhookRoutes(hook)
	require.NoError(t, err)
	routes := http.NewServeMux()
	routes.Handle("/payment/", callbacks)
	routes.Handle("/", actualWeb)
	listener, err := net.Listen("tcp", "0.0.0.0:8081")
	require.NoError(t, err)
	server := &http.Server{Handler: routes, ReadHeaderTimeout: 2 * time.Second}
	defer server.Close()
	go func() { _ = server.Serve(listener) }()
	req := request()
	raw, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	req.Body.Close()
	fixture, err := json.Marshal(map[string]any{"headers": req.Header, "body": string(raw)})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile("/tmp/p132-request.json", fixture, 0600))
	require.NoError(t, os.WriteFile("/tmp/p132-ready", []byte("ready"), 0600))
	deadline := time.NewTimer(90 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-deadline.C:
			t.Fatal("owned browser completion deadline")
		case <-ticker.C:
			if _, err := os.Stat("/tmp/p132-complete"); err != nil {
				continue
			}
			var inbox, events, jobs, rights, times int
			require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM payment_inbox),(SELECT count(*) FROM financial_events),(SELECT count(*) FROM fulfillment_jobs),(SELECT count(*) FROM access_periods),(SELECT count(*) FROM payment_inbox WHERE paid_at IS NOT NULL)`).Scan(&inbox, &events, &jobs, &rights, &times))
			require.Equal(t, 1, inbox)
			require.Zero(t, events)
			require.Zero(t, jobs)
			require.Zero(t, rights)
			require.Zero(t, times)
			t.Log("real browser callbacks committed exactly one inbox; no financial event, job, entitlement or client paid time")
			return
		}
	}
}
