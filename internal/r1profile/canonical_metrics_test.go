package r1profile

import (
	"encoding/base64"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func metricsRequest(s *Startup, method, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/metrics", nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	return w
}
func TestCanonicalMetricsSQLStartupPrivateDuringHoldAndPrimaryFailure(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	require.Equal(t, 404, metricsRequest(f.startup, "GET", "").Code)
	require.Equal(t, 404, metricsRequest(&Startup{}, "GET", "").Code)
	cfg := *f.cfg.Auth
	config := *cfg.Config
	config.MetricsToken = "fixture-private-metrics-" + strings.Repeat("m", 40)
	cfg.Config = &config
	startupConfig := f.cfg
	startupConfig.Auth = &cfg
	started, err := NewStartup(t.Context(), startupConfig)
	require.NoError(t, err)
	defer started.close()
	for _, token := range []string{"", "wrong", config.JWTAdminSecret, config.JWTUserSecret} {
		require.Equal(t, 401, metricsRequest(started, "GET", token).Code)
	}
	require.Equal(t, 405, metricsRequest(started, "POST", config.MetricsToken).Code)
	_, err = f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=true;UPDATE sales_policy SET mode='open',revision=revision+1;UPDATE sales_policy SET mode='paused',revision=revision+1 WHERE scope='all'`)
	require.NoError(t, err)
	identity := uuid.NewString()
	attempt := uuid.NewString()
	_, err = f.f.DB.Exec(`INSERT INTO remote_identities(id,user_id,mode,epoch,remote_ref,state) VALUES($1,$2,'ordinary',1,'fixture/metrics','current')`, identity, f.f.OtherOwner)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`INSERT INTO vpn_write_attempts(id,identity_id,restore_epoch,identity_epoch,generation,desired,phase,started_at) SELECT $1,$2,restore_epoch,1,1,'{}','unknown',clock_timestamp()-interval '40 seconds' FROM security_recovery_state WHERE singleton`, attempt, identity)
	require.NoError(t, err)
	snapshot := func() string {
		var raw string
		require.NoError(t, f.f.DB.QueryRow(`SELECT jsonb_build_object('root',(SELECT jsonb_agg(to_jsonb(s)) FROM security_recovery_state s),'sales',(SELECT jsonb_agg(to_jsonb(s) ORDER BY scope) FROM sales_policy s),'money',(SELECT jsonb_agg(to_jsonb(s) ORDER BY id) FROM financial_events s))::text`).Scan(&raw))
		return raw
	}
	before := snapshot()
	var wg sync.WaitGroup
	responses := make(chan *httptest.ResponseRecorder, 4)
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); responses <- metricsRequest(started, "GET", config.MetricsToken) }()
	}
	wg.Wait()
	close(responses)
	for w := range responses {
		require.Equal(t, 200, w.Code, w.Body.String())
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		require.Contains(t, w.Header().Get("Content-Type"), "text/plain")
		for _, metric := range []string{"fusion_security_recovery_hold 1\n", "fusion_sales_paused_scopes 1\n", "fusion_remote_write_unknown 1\n", "fusion_paid_orders_pending ", "fusion_oldest_due_seconds ", "fusion_db_pool_max 8\n", "fusion_redis_oom_errors_total 0\n"} {
			require.Contains(t, w.Body.String(), metric)
		}
		for _, private := range []string{config.MetricsToken, config.JWTAdminSecret, f.f.Owner, f.f.OtherOwner, identity, attempt, "fixture/metrics"} {
			require.NotContains(t, w.Body.String(), private)
		}
	}
	require.JSONEq(t, before, snapshot())
	require.Equal(t, 503, func() int {
		w := httptest.NewRecorder()
		started.handler().ServeHTTP(w, httptest.NewRequest("GET", "/readyz", nil))
		return w.Code
	}())
	require.NoError(t, started.db.Close())
	down := metricsRequest(started, "GET", config.MetricsToken)
	require.Equal(t, 503, down.Code)
	require.NotContains(t, down.Body.String(), "fusion_")
	require.Equal(t, 401, metricsRequest(started, "GET", "").Code)
	live := httptest.NewRecorder()
	started.handler().ServeHTTP(live, httptest.NewRequest("GET", "/livez", nil))
	require.Equal(t, 200, live.Code)
}

func TestCanonicalMetricsSQLDedicatedAuthorityRejectsSecretReuse(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	for _, reuse := range []string{"admin", "user", "mfa", "merchant", "payload"} {
		t.Run(reuse, func(t *testing.T) {
			cfg := *f.cfg.Auth
			config := *cfg.Config
			cfg.Config = &config
			startupConfig := f.cfg
			startupConfig.Auth = &cfg
			switch reuse {
			case "admin":
				config.MetricsToken = config.JWTAdminSecret
			case "user":
				config.MetricsToken = config.JWTUserSecret
			case "mfa":
				config.MetricsToken = base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
			case "merchant", "payload":
				business := businessFixturePolicy()
				business.Checkout = localCheckoutFixture("http://127.0.0.1:1")
				startupConfig.Business = business
				if reuse == "merchant" {
					config.MetricsToken = business.Checkout.Secret
				} else {
					config.MetricsToken = base64.StdEncoding.EncodeToString(business.Checkout.PayloadKeys["fixture"])
				}
			}
			denied, err := NewStartup(t.Context(), startupConfig)
			if denied != nil {
				_ = denied.close()
			}
			require.ErrorIs(t, err, ErrStartup)
		})
	}
}
