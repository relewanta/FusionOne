package v1candidate_test

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/stretchr/testify/require"
	"io"
	"net"
	"net/http"
	"os"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/container"
	"remnawave-fusion/internal/db/v1candidate"
	r1http "remnawave-fusion/internal/http"
	"remnawave-fusion/internal/state"
	"sync"
	"testing"
	"time"
)

// Native Prometheus/Alertmanager run beside this test in the same owned isolated
// network. No production main, bot, worker, provider or native driver is started.
func TestOperationalMetricsActualSQLPrivateScrapeNativeAlertsAndPrimaryFailure(t *testing.T) {
	if os.Getenv("INTEGRATION_PROMETHEUS_URL") == "" {
		t.Skip("requires owned P125 Prometheus/Alertmanager pipeline")
	}
	require.Equal(t, "http://prometheus:9090", os.Getenv("INTEGRATION_PROMETHEUS_URL"))
	require.NotEmpty(t, os.Getenv("INTEGRATION_REDIS_ADDR"))
	db, q, healthy := v1candidate.OperationalAlertPipelineFixture(t)
	sm := state.New(os.Getenv("INTEGRATION_REDIS_ADDR"))
	t.Cleanup(func() { _ = sm.Client().Close() })
	const token = "synthetic-only-p125-private-metrics-token"
	app := &container.Container{Config: &config.Config{MetricsToken: token}, State: sm, OperationalMetrics: q}
	mux := http.NewServeMux()
	r1http.RegisterPrivateMetrics(mux, app)
	expected := map[string]bool{"FusionDueBoundaryDelayed": true, "FusionRemoteWriteUnknown": true, "FusionSecurityRecoveryHold": true, "FusionPausedCheckoutInFlight": true, "FusionCanonicalTelemetryUnavailable": true, "FusionPoolTelemetryUnavailable": true, "FusionBackupTelemetryUnavailable": true, "FusionHTTPTelemetryUnavailable": true, "FusionDiskTelemetryUnavailable": true, "FusionDeviceTelemetryUnavailable": true, "FusionTopologyTelemetryUnavailable": true, "FusionTrafficTelemetryUnavailable": true, "FusionDatabasePoolPressure": true, "FusionBackupStale": true, "FusionPrivateHTTPFailed": true, "FusionDiskReserveLow": true, "FusionDeviceFailure": true, "FusionTopologyFailure": true, "FusionTrafficFailure": true}
	var mu sync.Mutex
	events := map[string]map[string]int{"firing": {}, "resolved": {}}
	invalid := 0
	mux.HandleFunc("GET /fixture/ready", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ready") })
	mux.HandleFunc("POST /hook", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Status string `json:"status"`
			Alerts []struct {
				Labels map[string]string `json:"labels"`
			} `json:"alerts"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&input) != nil {
			http.Error(w, "invalid", 400)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if input.Status != "firing" && input.Status != "resolved" {
			invalid++
			http.Error(w, "invalid", 400)
			return
		}
		for _, a := range input.Alerts {
			if len(a.Labels) != 2 || a.Labels["severity"] != "warning" || !expected[a.Labels["alertname"]] {
				invalid++
				http.Error(w, "invalid labels", 400)
				return
			}
		}
		for _, a := range input.Alerts {
			events[input.Status][a.Labels["alertname"]]++
		}
		w.WriteHeader(200)
	})
	listener, err := net.Listen("tcp", "0.0.0.0:8081")
	require.NoError(t, err)
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second}
	errors := make(chan error, 1)
	go func() { errors <- server.Serve(listener) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = server.Shutdown(ctx)
		require.ErrorIs(t, <-errors, http.ErrServerClosed)
	})
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}}
	t.Cleanup(client.CloseIdleConnections)
	request := func(url, auth string) (int, []byte, error) {
		r, e := http.NewRequestWithContext(t.Context(), "GET", url, nil)
		if e != nil {
			return 0, nil, e
		}
		if auth != "" {
			r.Header.Set("Authorization", "Bearer "+auth)
		}
		response, e := client.Do(r)
		if e != nil {
			return 0, nil, e
		}
		defer response.Body.Close()
		raw, e := io.ReadAll(io.LimitReader(response.Body, 65536))
		return response.StatusCode, raw, e
	}
	code, _, err := request("http://127.0.0.1:8081/metrics", "")
	require.NoError(t, err)
	require.Equal(t, 401, code)
	code, raw, err := request("http://127.0.0.1:8081/metrics", token)
	require.NoError(t, err)
	require.Equal(t, 200, code)
	require.Contains(t, string(raw), "fusion_oldest_due_seconds 400\n")
	require.Contains(t, string(raw), "fusion_remote_write_unknown_age_seconds 400\n")
	waitEvents := func(status string, names ...string) {
		t.Helper()
		deadline := time.Now().Add(45 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			all := true
			for _, name := range names {
				if events[status][name] == 0 {
					all = false
				}
			}
			bad := invalid
			mu.Unlock()
			require.Zero(t, bad, "private receiver rejects any unapproved label")
			if all {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("native %s delivery deadline for %v", status, names)
	}
	// Native evaluation consumes actual SQL+Redis through the private token route.
	initial := []string{"FusionDueBoundaryDelayed", "FusionRemoteWriteUnknown", "FusionSecurityRecoveryHold", "FusionPausedCheckoutInFlight"}
	waitEvents("firing", initial...)
	healthy()
	waitEvents("resolved", initial...)
	// Stop only the owned primary handle: the HTTP process and Redis stay alive.
	// A healthy process must not publish legacy/zero aggregates during this outage.
	require.NoError(t, db.Close())
	code, raw, err = request("http://127.0.0.1:8081/metrics", token)
	require.NoError(t, err)
	require.Equal(t, 503, code)
	require.NotContains(t, string(raw), "fusion_")
	waitEvents("firing", "FusionCanonicalTelemetryUnavailable", "FusionPoolTelemetryUnavailable")
	code, raw, err = request("http://prometheus:9090/api/v1/query?query=up%7Bjob%3D%22fusion-r1%22%7D", "")
	require.NoError(t, err)
	require.Equal(t, 200, code)
	var query struct {
		Status string `json:"status"`
		Data   struct {
			Result []struct {
				Value []json.RawMessage `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(raw, &query))
	require.Equal(t, "success", query.Status)
	require.Len(t, query.Data.Result, 1)
	require.Len(t, query.Data.Result[0].Value, 2)
	require.JSONEq(t, `"0"`, string(query.Data.Result[0].Value[1]))
	mu.Lock()
	defer mu.Unlock()
	for _, status := range []string{"firing", "resolved"} {
		for _, name := range initial {
			require.Positive(t, events[status][name])
		}
	}
	require.Zero(t, invalid)
	t.Log("actual SQL/Redis/private scrape -> native firing/resolved; primary503 -> up0 + canonical/pool unavailable; fixed aggregate labels only")
}
