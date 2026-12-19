package v1candidate

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
)

func quotaHTTPPayload(raw int64) string {
	return fmt.Sprintf(`{"response":{"id":42,"username":"fixture-bypass","status":"ACTIVE","trafficLimitStrategy":"NO_RESET","trafficLimitBytes":10000000000,"userTraffic":{"usedTrafficBytes":%d,"lifetimeUsedTrafficBytes":%d}}}`, raw, raw)
}
func httpFixtureBinding(context.Context, QuotaReadTarget) (RemnawaveCounterIdentity, error) {
	return RemnawaveCounterIdentity{ID: 42, Username: "fixture-bypass"}, nil
}
func httpFixtureToken(context.Context) (string, error) { return "synthetic-read-token", nil }
func TestQuotaHTTPReadBoundedOriginIdentityAndRedaction(t *testing.T) {
	at := time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC)
	var mode atomic.Int64
	var requests atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/api/users/42" || r.Header.Get("Authorization") != "Bearer synthetic-read-token" {
			w.WriteHeader(400)
			return
		}
		switch mode.Load() {
		case 1:
			w.Header().Set("Location", "https://other.invalid/token-sentinel")
			w.WriteHeader(302)
		case 2:
			w.WriteHeader(500)
			fmt.Fprint(w, "secret-error-body-sentinel")
		case 3:
			fmt.Fprint(w, strings.Repeat("x", (1<<20)+1))
		case 4:
			<-r.Context().Done()
		default:
			fmt.Fprint(w, quotaHTTPPayload(9007199254740993))
		}
	}))
	defer server.Close()
	reader, err := NewRemnawaveQuotaReader(server.URL, server.Client(), httpFixtureToken, httpFixtureBinding, func() time.Time { return at })
	require.NoError(t, err)
	target := QuotaReadTarget{Scope: QuotaCounterScope{userA, id(2301), id(2300), 1, 1}, RemoteRef: "42"}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	v, err := reader(ctx, target)
	require.NoError(t, err)
	require.EqualValues(t, 9007199254740993, v.Sample.RawLifetime)
	for _, m := range []int64{1, 2, 3} {
		mode.Store(m)
		_, err = reader(ctx, target)
		require.ErrorIs(t, err, ErrQuotaRead)
		require.NotContains(t, err.Error(), "sentinel")
	}
	require.EqualValues(t, 4, requests.Load(), "redirect was not followed")
	target.RemoteRef = "43"
	_, err = reader(ctx, target)
	require.ErrorIs(t, err, ErrQuotaRead)
	require.EqualValues(t, 4, requests.Load())
	target.RemoteRef = "42"
	_, err = reader(context.Background(), target)
	require.ErrorIs(t, err, ErrQuotaRead)
	mode.Store(4)
	short, stop := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer stop()
	_, err = reader(short, target)
	require.ErrorIs(t, err, ErrQuotaRead)
	_, err = NewRemnawaveQuotaReader("http://localhost", server.Client(), httpFixtureToken, httpFixtureBinding, func() time.Time { return at })
	require.ErrorIs(t, err, ErrQuotaRead)
}

type httpFixtureCounterAuthority struct{}

func (httpFixtureCounterAuthority) VerifyCounter(scope QuotaCounterScope, v QuotaObservation, action string) error {
	if scope != v.QuotaCounterScope || action != "sample" || !strings.HasPrefix(v.Reference, "panel_counter_") {
		return ErrCounterProof
	}
	return nil
}
func TestQuotaCollectorSQLActualHTTPReceiptRestartAndBudget(t *testing.T) {
	db, s, v, now := quotaObservationFixtureRef(t, "42")
	s.SetCounterAuthority(httpFixtureCounterAuthority{})
	var requests atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		fmt.Fprint(w, quotaHTTPPayload(1_000_000_000))
	}))
	defer server.Close()
	reader, err := NewRemnawaveQuotaReader(server.URL, server.Client(), httpFixtureToken, httpFixtureBinding, func() time.Time { return *now })
	require.NoError(t, err)
	sampler, err := NewQuotaSampler(s, "fixture-quota-sampler", time.Second, 10*time.Second, sampleApproval, reader)
	require.NoError(t, err)
	collector, err := NewQuotaCollector(sampler, 10*time.Second, 8)
	require.NoError(t, err)
	_, err = collector.Sweep(context.Background())
	require.ErrorIs(t, err, actor.ErrForbidden)
	worker := actor.WithContext(context.Background(), actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: "fixture-quota-sampler"})
	result, err := collector.Sweep(worker)
	require.NoError(t, err)
	require.Equal(t, 1, result.Applied)
	result, err = collector.Sweep(worker)
	require.NoError(t, err)
	require.Zero(t, result.Attempted)
	require.EqualValues(t, 1, requests.Load())
	*now = now.Add(10 * time.Second)
	restarted, err := NewQuotaCollector(sampler, 10*time.Second, 8)
	require.NoError(t, err)
	result, err = restarted.Sweep(worker)
	require.NoError(t, err)
	require.Equal(t, 1, result.Applied)
	var used int64
	require.NoError(t, db.QueryRow(`SELECT billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, v.OwnerID).Scan(&used))
	require.EqualValues(t, 1_000_000_000, used, "same total is not billed again after restart")
	// Budget refusal occurs before network; retry is bounded to the next cycle.
	*now = now.Add(10 * time.Second)
	deny, err := NewQuotaSampler(s, "fixture-quota-sampler", time.Second, 10*time.Second, func(context.Context, QuotaCounterScope) error { return ErrCounterProof }, reader)
	require.NoError(t, err)
	denied, err := NewQuotaCollector(deny, 10*time.Second, 8)
	require.NoError(t, err)
	result, err = denied.Sweep(worker)
	require.ErrorIs(t, err, ErrQuotaCollect)
	require.Equal(t, 1, result.Failed)
	require.EqualValues(t, 2, requests.Load())
	_, err = NewQuotaCollector(sampler, 11*time.Second, 8)
	require.ErrorIs(t, err, ErrCounterProof)
	ctx, cancel := context.WithCancel(worker)
	err = collector.Run(ctx, func(QuotaSweepResult) { cancel() })
	require.ErrorIs(t, err, context.Canceled)
}
