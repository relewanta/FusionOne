package nativepanel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/db/v1candidate"
)

type observationTransportFunc func(*http.Request) (*http.Response, error)

func (f observationTransportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNativePanelObserveTargetIsFrozenBeforeAsynchronousSDKReads(t *testing.T) {
	u := fixtureUser()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"response": u})
	}))
	defer server.Close()
	target, frozen := targetFor(u), targetFor(u)
	hc := server.Client()
	base := hc.Transport
	var once sync.Once
	hc.Transport = observationTransportFunc(func(r *http.Request) (*http.Response, error) {
		once.Do(func() {
			*target.Devices = 99
			*target.Expiry = target.Expiry.Add(time.Hour)
			*target.TrafficLimitBytes = 10000
			target.Squads[0] = uuid.NewString()
		})
		return base.RoundTrip(r)
	})
	c, err := remapi.NewClient(server.URL, remapi.StaticToken{Token: "LOCAL-ONLY"}, remapi.WithClient(hc))
	require.NoError(t, err)
	b, err := NewBackend(remapi.NewClientExt(c))
	require.NoError(t, err)
	binding := Binding{ID: u.ID, Username: u.Username, Mode: "bypass"}
	result, err := b.ObserveTarget(t.Context(), binding, target)
	require.NoError(t, err)
	require.True(t, result.ObservedFor(binding, frozen))
	require.False(t, result.ObservedFor(binding, target), "later caller mutations cannot redefine the observed absolute target")
}

func TestNativePanelObserveRequiresConsecutiveExactIdentitySamples(t *testing.T) {
	for _, test := range []struct {
		pattern  string
		reads    int
		observed bool
	}{
		{"match,match", 2, true}, {"stale,match,match", 3, true},
		{"match,stale,match", 3, false}, {"error,match,match", 3, true},
		{"error,error,error", 3, false}, {"foreign", 1, false},
	} {
		t.Run(test.pattern, func(t *testing.T) {
			var gets atomic.Int32
			sequence := strings.Split(test.pattern, ",")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" {
					t.Error("observer must never write")
					w.WriteHeader(405)
					return
				}
				index := int(gets.Add(1)) - 1
				if index >= len(sequence) {
					t.Error("read budget exceeded")
					w.WriteHeader(500)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				u := fixtureUser()
				switch sequence[index] {
				case "error":
					w.WriteHeader(503)
					fmt.Fprint(w, "PRIVATE-RESPONSE")
					return
				case "stale":
					u.Status = remapi.UserItemInfoStatusDISABLED
				case "foreign":
					u.ID++
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"response": u})
			}))
			defer server.Close()
			c, err := remapi.NewClient(server.URL, remapi.StaticToken{Token: "LOCAL-ONLY"}, remapi.WithClient(server.Client()))
			require.NoError(t, err)
			b, err := NewBackend(remapi.NewClientExt(c))
			require.NoError(t, err)
			u := fixtureUser()
			binding := Binding{ID: u.ID, Username: u.Username, Mode: "bypass"}
			target := targetFor(u)
			result, err := b.ObserveTarget(t.Context(), binding, target)
			if test.observed {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
			require.Equal(t, test.observed, result.ObservedFor(binding, target))
			require.Equal(t, test.reads, result.Reads())
			require.EqualValues(t, test.reads, gets.Load())
			if test.observed {
				require.Equal(t, 2, result.ConsecutiveMatches())
			}
			_, isCompletion := any(result).(v1candidate.VPNCompletion)
			require.False(t, isCompletion)
			_, isDriver := any(b).(v1candidate.VPNDriver)
			require.False(t, isDriver)
			raw, err := json.Marshal(result)
			require.NoError(t, err)
			require.Equal(t, "{}", string(raw))
			require.NotContains(t, fmt.Sprintf("%v %#v", result, result), "PRIVATE")
		})
	}
}

func TestNativePanelObserveStableReturnsOnlyConsecutiveIdenticalFullSnapshots(t *testing.T) {
	for _, test := range []struct {
		name  string
		reads int
		ok    bool
	}{
		{name: "two identical snapshots", reads: 2, ok: true},
		{name: "one stale snapshot then stable pair", reads: 3, ok: true},
		{name: "changing snapshots", reads: 3, ok: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var gets atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Errorf("unexpected modifying request %s", r.Method)
					w.WriteHeader(http.StatusMethodNotAllowed)
					return
				}
				index := int(gets.Add(1))
				u := fixtureUser()
				if test.name == "one stale snapshot then stable pair" && index == 1 {
					u.HwidDeviceLimit = remapi.NilInt{Value: 9}
				}
				if test.name == "changing snapshots" && index == 2 {
					u.HwidDeviceLimit = remapi.NilInt{Value: 9}
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"response": u})
			}))
			defer server.Close()
			client, err := remapi.NewClient(server.URL, remapi.StaticToken{Token: "LOCAL-ONLY"}, remapi.WithClient(server.Client()))
			require.NoError(t, err)
			backend, err := NewBackend(remapi.NewClientExt(client))
			require.NoError(t, err)
			u := fixtureUser()
			observation, err := backend.ObserveStable(t.Context(), Binding{ID: u.ID, Username: u.Username, Mode: "ordinary"})
			if test.ok {
				require.NoError(t, err)
				require.Equal(t, "ACTIVE", observation.status)
			} else {
				require.ErrorIs(t, err, ErrObservation)
			}
			require.EqualValues(t, test.reads, gets.Load())
			if test.ok {
				require.Equal(t, int64(3), *observation.target().Devices)
			}
		})
	}
}

func TestNativePanelObserveLostWriteResponseAfterBackendReconstructionDoesNotReplay(t *testing.T) {
	var mu sync.Mutex
	u := fixtureUser()
	patches := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == "PATCH" {
			patches++
			u.Status = remapi.UserItemInfoStatusDISABLED
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error("local response-drop fixture failed")
				return
			}
			_ = conn.Close()
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"response": u})
	}))
	defer server.Close()
	c, err := remapi.NewClient(server.URL, remapi.StaticToken{Token: "LOCAL-ONLY"}, remapi.WithClient(server.Client()))
	require.NoError(t, err)
	b, err := NewBackend(remapi.NewClientExt(c))
	require.NoError(t, err)
	binding := Binding{ID: u.ID, Username: u.Username, Mode: "ordinary"}
	_, err = b.Apply(t.Context(), binding, v1candidate.VPNNativeTarget{})
	require.ErrorIs(t, err, ErrWriteUnknown)
	restarted, err := NewBackend(remapi.NewClientExt(c))
	require.NoError(t, err)
	result, err := restarted.ObserveTarget(t.Context(), binding, v1candidate.VPNNativeTarget{})
	require.NoError(t, err)
	require.True(t, result.ObservedFor(binding, v1candidate.VPNNativeTarget{}))
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, 1, patches, "observed target is never authority to retry/resolve the unknown write")
}

func TestNativePanelObserveCancellationAndInvalidTargetStayBounded(t *testing.T) {
	var gets atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gets.Add(1)
		<-r.Context().Done()
	}))
	defer server.Close()
	c, err := remapi.NewClient(server.URL, remapi.StaticToken{Token: "LOCAL-ONLY"}, remapi.WithClient(server.Client()))
	require.NoError(t, err)
	b, err := NewBackend(remapi.NewClientExt(c))
	require.NoError(t, err)
	u := fixtureUser()
	binding := Binding{ID: u.ID, Username: u.Username, Mode: "ordinary"}
	_, err = b.ObserveTarget(t.Context(), binding, v1candidate.VPNNativeTarget{Enabled: true})
	require.ErrorIs(t, err, ErrTarget)
	require.Zero(t, gets.Load())
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	result, err := b.ObserveTarget(ctx, binding, v1candidate.VPNNativeTarget{})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.False(t, result.ObservedFor(binding, v1candidate.VPNNativeTarget{}))
	require.Less(t, time.Since(start), time.Second)
	require.LessOrEqual(t, gets.Load(), int32(1))
}
