package v1candidate_test

import (
	"context"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"remnawave-fusion/internal/db/v1candidate"
	apphttp "remnawave-fusion/internal/http"
	"remnawave-fusion/internal/http/webhook"
	"strings"
	"sync"
	"testing"
)

func TestCanonicalWebhookActualRouterDurableAckReplayAndNoGrantOrClientPaidTime(t *testing.T) {
	db, money, provider, request := v1candidate.CanonicalWebhookHTTPFixture(t)
	base := webhook.NewHandler(nil, nil, nil, nil, nil, nil)
	_, err := apphttp.R1WebhookRoutes(base)
	require.Error(t, err)
	_, err = apphttp.R1WebhookRoutes(nil)
	require.Error(t, err)
	var empty v1candidate.MoneyStore
	_, err = base.WithR1Payments(provider, &empty)
	require.Error(t, err)
	_, err = base.WithR1Payments(nil, money)
	require.Error(t, err)
	_, err = base.WithR1Payments(provider, nil)
	require.Error(t, err)
	bound, err := base.WithR1Payments(provider, money)
	require.NoError(t, err)
	routes, err := apphttp.R1WebhookRoutes(bound)
	require.NoError(t, err)
	server := httptest.NewServer(routes)
	defer server.Close()
	client := server.Client()
	send := func(r *http.Request) int {
		r.URL.Scheme = "http"
		r.URL.Host = strings.TrimPrefix(server.URL, "http://")
		response, err := client.Do(r)
		require.NoError(t, err)
		defer response.Body.Close()
		return response.StatusCode
	}
	t.Run("authentication_method_media_and_body_limits", func(t *testing.T) {
		r := request()
		r.Header.Del("X-Secret")
		require.Equal(t, 401, send(r))
		r = request()
		r.Method = "GET"
		require.Equal(t, 405, send(r))
		r = request()
		r.URL.Path = "/payment/webhook/unsupported"
		require.Equal(t, 400, send(r))
		r = request()
		r.Header.Set("Content-Type", "text/plain")
		require.Equal(t, 400, send(r))
		r = request()
		r.Body = http.NoBody
		r.ContentLength = 0
		require.Equal(t, 400, send(r))
		r = request()
		oversized := "{\"payload\":\"" + strings.Repeat("x", 65536) + "\"}"
		r.Body = http.NoBody
		large, _ := http.NewRequest("POST", r.URL.String(), strings.NewReader(oversized))
		large.Header = r.Header.Clone()
		require.Equal(t, 400, send(large))
		var count int
		require.NoError(t, db.QueryRow(`SELECT count(*) FROM payment_inbox`).Scan(&count))
		require.Zero(t, count)
	})
	t.Run("concurrent_delivery_commits_one_inbox_before_ack", func(t *testing.T) {
		var wg sync.WaitGroup
		codes := make(chan int, 8)
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() { defer wg.Done(); codes <- send(request()) }()
		}
		wg.Wait()
		close(codes)
		for code := range codes {
			require.Equal(t, 200, code)
		}
		var inbox, events, jobs, rights, paidTimes int
		require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM payment_inbox),(SELECT count(*) FROM financial_events),(SELECT count(*) FROM fulfillment_jobs),(SELECT count(*) FROM access_periods),(SELECT count(*) FROM payment_inbox WHERE paid_at IS NOT NULL)`).Scan(&inbox, &events, &jobs, &rights, &paidTimes))
		require.Equal(t, 1, inbox)
		require.Zero(t, events)
		require.Zero(t, jobs)
		require.Zero(t, rights)
		require.Zero(t, paidTimes, "client timestamp must not become authoritative")
		var stored string
		require.NoError(t, db.QueryRow(`SELECT jsonb_build_object('origin',origin,'state',state)::text FROM payment_inbox`).Scan(&stored))
		require.JSONEq(t, `{"origin":"webhook","state":"received"}`, stored)
	})
	t.Run("transaction_failure_is_not_an_ack", func(t *testing.T) {
		// An INSERT trigger also runs before duplicate conflict handling: failure
		// must close ACK even though an earlier identical callback was durable.
		_, err := db.Exec(`CREATE FUNCTION fixture_callback_commit_failure() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic inbox failure'; END $$; CREATE TRIGGER fixture_callback_commit_failure BEFORE INSERT ON payment_inbox FOR EACH ROW EXECUTE FUNCTION fixture_callback_commit_failure()`)
		require.NoError(t, err)
		require.Equal(t, 503, send(request()))
		_, err = db.Exec(`DROP TRIGGER fixture_callback_commit_failure ON payment_inbox`)
		require.NoError(t, err)
		require.Equal(t, 200, send(request()))
	})
	t.Run("canceled_request_and_primary_outage_never_use_legacy_fallback", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		r := request().WithContext(ctx)
		w := httptest.NewRecorder()
		routes.ServeHTTP(w, r)
		require.Equal(t, 503, w.Code)
		require.NoError(t, db.Close())
		require.Equal(t, 503, send(request()))
		// Nil legacy manager/repository would panic if a fallback were attempted.
	})
}
