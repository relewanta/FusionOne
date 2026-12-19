package v1candidate_test

import (
	"context"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"os"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/container"
	"remnawave-fusion/internal/db/v1candidate"
	r1http "remnawave-fusion/internal/http"
	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/r1profile"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"testing"
	"time"
)

func TestOperationalMetricsPrivateHTTPCanonicalSQLRedisNoFallback(t *testing.T) {
	db, queue, owner, order := v1candidate.OperationalMetricsHTTPFixture(t)
	addr := os.Getenv("INTEGRATION_REDIS_ADDR")
	require.NotEmpty(t, addr)
	sm := state.New(addr)
	t.Cleanup(func() { _ = sm.Client().Close() })
	const token = "synthetic-private-metrics-token-0123456789"
	app := &container.Container{Config: &config.Config{MetricsToken: token}, State: sm, OperationalMetrics: queue}
	mux := http.NewServeMux()
	r1http.RegisterPrivateMetrics(mux, app)
	send := func(auth string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/metrics", nil)
		r.Header.Set("Authorization", "Bearer "+auth)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	require.Equal(t, 401, send("").Code)
	require.Equal(t, 401, send("wrong").Code)
	w := send(token)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	for _, metric := range []string{"fusion_paid_orders_pending 1\n", "fusion_due_accounts 1\n", "fusion_oldest_due_seconds 20\n", "fusion_remote_write_unknown 1\n", "fusion_remote_write_unknown_age_seconds 40\n", "fusion_security_recovery_hold 1\n", "fusion_sales_paused_scopes 1\n", "fusion_checkout_inflight 1\n", "fusion_redis_oom_errors_total 0\n", "fusion_db_pool_max "} {
		require.Contains(t, w.Body.String(), metric)
	}
	for _, secret := range []string{owner, order, token, "fixture/", "{", "fusion_bypass_sync_age_seconds", "fusion_notifications_pending", "fusion_backup", "fusion_disk", "fusion_http"} {
		require.NotContains(t, w.Body.String(), secret)
	}
	var missing *v1candidate.VPNQueue
	app.OperationalMetrics = missing // typed nil is configured and unavailable
	require.Equal(t, 503, send(token).Code)
	app.OperationalMetrics = queue
	require.NoError(t, db.Close())
	w = send(token)
	require.Equal(t, 503, w.Code)
	require.NotContains(t, w.Body.String(), "fusion_")
	require.Equal(t, 401, send("").Code)
	app.Config.MetricsToken = ""
	require.Equal(t, 404, send(token).Code)
}

func TestOperationalMetricsSourcesExplicitBinding(t *testing.T) {
	db, a, d, transitions, q, _, now, _, authority, ownerAuthority, promoAuthority := v1candidate.SourceProfileAdapterFixture(t)
	v1candidate.SourceProfileLegalFixture(t, db, now)
	profile, err := r1profile.NewSources(r1profile.SourceConfig{Allocator: a, Drafts: d, Queue: q, Transitions: transitions, Authority: authority, OwnerAuthority: ownerAuthority, PromoAuthority: promoAuthority, WorkerID: "fixture-metrics-worker", Retry: time.Minute, PreviewTTL: time.Minute, PreviewCapacity: 8, Now: func() time.Time { return *now }, User: service.NewUserService(nil, nil, nil), Owner: &admin.Handler{}})
	require.NoError(t, err)
	require.Same(t, q, profile.Metrics)
	app := &container.Container{OperationalMetrics: profile.Metrics}
	_, err = app.OperationalMetrics.ReadOperationalMetrics(context.Background())
	require.Error(t, err, "missing recovery/sales source must remain unavailable")
}
