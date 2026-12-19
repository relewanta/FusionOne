package v1candidate

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestStockQuotaAuthenticatedObservationNotTerminalProof(t *testing.T) {
	var mu sync.Mutex
	status := "DISABLED"
	var raw int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/users/42" || r.Header.Get("Authorization") != "Bearer synthetic-read-token" {
			w.WriteHeader(403)
			return
		}
		mu.Lock()
		currentStatus, currentRaw := status, raw
		mu.Unlock()
		fmt.Fprintf(w, `{"response":{"id":42,"username":"fixture-bypass","status":%q,"trafficLimitStrategy":"NO_RESET","trafficLimitBytes":10000000000,"userTraffic":{"usedTrafficBytes":%d,"lifetimeUsedTrafficBytes":%d}}}`, currentStatus, currentRaw, currentRaw)
	}))
	defer server.Close()
	at := time.Now().UTC().Truncate(time.Microsecond)
	_, err := NewStockQuotaSource(server.URL, server.Client(), httpFixtureToken, httpFixtureBinding, func() time.Time { return at }, "")
	require.ErrorIs(t, err, ErrCounterProof)
	source, err := NewStockQuotaSource(server.URL, server.Client(), httpFixtureToken, httpFixtureBinding, func() time.Time { return at }, StockObservationKind)
	require.NoError(t, err)
	target := QuotaReadTarget{Scope: QuotaCounterScope{userA, id(2301), id(2300), 1, 0}, RemoteRef: "42"}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	v, err := source.Read(ctx, target)
	require.NoError(t, err)
	require.NoError(t, source.VerifyCounter(target.Scope, v, "open"))
	require.NoError(t, source.VerifyCounter(target.Scope, v, "closed"))
	require.ErrorIs(t, source.VerifyCounter(target.Scope, v, "historical"), ErrCounterProof)
	require.ErrorIs(t, source.VerifyCounter(target.Scope, v, "reissue"), ErrCounterProof)
	changed := v
	changed.Sample.RawLifetime++
	require.ErrorIs(t, source.VerifyCounter(target.Scope, changed, "sample"), ErrCounterProof)
	changed = v
	changed.NativeStatus = "ACTIVE"
	require.ErrorIs(t, source.VerifyCounter(target.Scope, changed, "closed"), ErrCounterProof)
	restarted, err := NewStockQuotaSource(server.URL, server.Client(), httpFixtureToken, httpFixtureBinding, func() time.Time { return at }, StockObservationKind)
	require.NoError(t, err)
	require.ErrorIs(t, restarted.VerifyCounter(target.Scope, v, "open"), ErrCounterProof)
	target.Scope.Generation = 1
	mu.Lock()
	status = "ACTIVE"
	raw = 3_000_000_000
	mu.Unlock()
	v, err = source.Read(ctx, target)
	require.NoError(t, err)
	require.NoError(t, source.VerifyCounter(target.Scope, v, "sample"))
	require.ErrorIs(t, source.VerifyCounter(target.Scope, v, "closed"), ErrCounterProof)
	target.Scope.Generation = 0
	_, err = source.Read(ctx, target)
	require.ErrorIs(t, err, ErrQuotaRead)
	require.NotContains(t, fmt.Sprint(source), "synthetic-read-token")
	require.True(t, strings.HasPrefix(v.Reference, "stock_counter_"))
}

func TestStockQuotaReissueRequiresIndependentDisabledZeroBaseline(t *testing.T) {
	var replacementRaw int64
	var mu sync.Mutex
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer synthetic-read-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var remoteID, raw int64
		switch r.URL.Path {
		case "/api/users/42":
			remoteID, raw = 42, 500
		case "/api/users/43":
			mu.Lock()
			remoteID, raw = 43, replacementRaw
			mu.Unlock()
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		fmt.Fprintf(w, `{"response":{"id":%d,"username":"fixture-bypass","status":"DISABLED","trafficLimitStrategy":"NO_RESET","trafficLimitBytes":10000000000,"userTraffic":{"usedTrafficBytes":%d,"lifetimeUsedTrafficBytes":%d}}}`, remoteID, raw, raw)
	}))
	defer server.Close()
	source, err := NewStockQuotaSource(server.URL, server.Client(), httpFixtureToken, func(_ context.Context, target QuotaReadTarget) (RemnawaveCounterIdentity, error) {
		if target.RemoteRef == "43" {
			return RemnawaveCounterIdentity{ID: 43, Username: "fixture-bypass"}, nil
		}
		return RemnawaveCounterIdentity{ID: 42, Username: "fixture-bypass"}, nil
	}, func() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }, StockObservationKind)
	require.NoError(t, err)
	old := QuotaReadTarget{Scope: QuotaCounterScope{userA, id(2301), id(2300), 1, 1}, RemoteRef: "42"}
	replacement := QuotaReadTarget{Scope: QuotaCounterScope{userA, id(2302), id(2300), 2, 1}, RemoteRef: "43"}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	v, err := source.ReadReissue(ctx, old, replacement)
	require.NoError(t, err)
	require.EqualValues(t, 500, v.Sample.RawLifetime)
	require.Equal(t, replacement.Scope.IdentityID, v.ReplacementID)
	require.NoError(t, source.VerifyCounter(old.Scope, v, "reissue"))
	require.ErrorIs(t, source.VerifyCounter(old.Scope, v, "open"), ErrCounterProof)
	v.ReplacementID = id(2303)
	require.ErrorIs(t, source.VerifyCounter(old.Scope, v, "reissue"), ErrCounterProof)
	mu.Lock()
	replacementRaw = 1
	mu.Unlock()
	_, err = source.ReadReissue(ctx, old, replacement)
	require.ErrorIs(t, err, ErrCounterProof)
	replacement.Scope.OwnerID = id(2304)
	_, err = source.ReadReissue(ctx, old, replacement)
	require.ErrorIs(t, err, ErrCounterProof)
}
