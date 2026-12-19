package nativepanel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/db/v1candidate"
)

// Source-matched two-hop counterexample, NOT a real Panel/Node acceptance test.
// Panel3.4.7@52321390 publishes Add/Remove events before replying; node-users
// workers run concurrency75, bulk workers25. Node3.4.1@44912631 has no fencing
// field in add/remove contracts. A queued Add can outlive both its HTTP caller
// and a successful Remove. These direct transport calls demonstrate why only a
// verified terminal executor may coordinate writes; they are not safe retries.
func TestNativePanelControlPlaneDisableCannotDrainQueuedNodeEnable(t *testing.T) {
	for _, tc := range []struct {
		name   string
		copies int
		cancel bool
	}{{"parallel-node-job", 1, false}, {"duplicate-old-node-job", 2, false}, {"cancelled-http-still-queued", 1, true}} {
		t.Run(tc.name, func(t *testing.T) {
			u := fixtureUser()
			target := targetFor(u)
			u.Status = remapi.UserItemInfoStatusDISABLED
			var mu sync.Mutex
			nodeEnabled := false
			patches := 0
			var events []string
			accepted := make(chan struct{})
			release := make(chan struct{})
			drained := make(chan struct{})
			var jobs sync.WaitGroup
			var once sync.Once
			t.Cleanup(func() { once.Do(func() { close(release) }); jobs.Wait() })
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodGet && r.URL.Path == "/api/internal-squads/"+u.ActiveInternalSquads[0].UUID.String()+"/accessible-nodes" {
					events = append(events, "accessible_nodes")
					_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{
						"squadUuid":       u.ActiveInternalSquads[0].UUID.String(),
						"accessibleNodes": []any{map[string]any{"uuid": "11111111-1111-4111-8111-111111111111", "nodeName": "owned", "countryCode": "", "configProfileUuid": "33333333-3333-4333-8333-333333333333", "configProfileName": "owned", "activeInbounds": []string{}}},
					}})
					return
				}
				active := false
				mu.Lock()
				if r.Method == "PATCH" {
					events = append(events, "patch")
					var body struct {
						Status string `json:"status"`
					}
					if json.NewDecoder(r.Body).Decode(&body) != nil {
						mu.Unlock()
						http.Error(w, "fixture", 400)
						return
					}
					patches++
					active = body.Status == "ACTIVE"
					if active {
						u.Status = remapi.UserItemInfoStatusACTIVE
						jobs.Add(tc.copies)
						for i := 0; i < tc.copies; i++ {
							go func() {
								defer jobs.Done()
								<-release // Node work intentionally ignores HTTP cancellation.
								mu.Lock()
								nodeEnabled = true
								mu.Unlock()
							}()
						}
						go func() { jobs.Wait(); close(drained) }()
						close(accepted)
					} else {
						u.Status = remapi.UserItemInfoStatusDISABLED
						nodeEnabled = false // Newer Remove actually finished first.
					}
				}
				snapshot := u
				mu.Unlock()
				if r.Method == http.MethodPost && r.URL.Path == "/api/connections/drop" {
					events = append(events, "drop")
					// This fixture accepts the stock scoped-drop call but leaves
					// queued Node jobs untouched to exercise stale-job resurrection.
					w.WriteHeader(http.StatusAccepted)
					return
				}
				if active && tc.cancel {
					<-r.Context().Done()
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"response": snapshot})
			}))
			t.Cleanup(server.Close)
			c, err := remapi.NewClient(server.URL, remapi.StaticToken{Token: "LOCAL-ONLY"}, remapi.WithClient(server.Client()))
			require.NoError(t, err)
			backend, err := NewBackend(remapi.NewClientExt(c))
			require.NoError(t, err)
			binding := Binding{ID: u.ID, Username: u.Username, Mode: "bypass"}
			if tc.cancel {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				result := make(chan error, 1)
				go func() { _, e := backend.Apply(ctx, binding, target); result <- e }()
				select {
				case <-accepted:
				case <-time.After(5 * time.Second): // Test watchdog, never W_server.
					t.Fatal("fixture did not accept enable")
				}
				cancel()
				require.ErrorIs(t, <-result, ErrWriteUnknown)
			} else {
				_, err = backend.Apply(t.Context(), binding, target)
				require.NoError(t, err)
			}
			_, err = backend.Apply(t.Context(), binding, v1candidate.VPNNativeTarget{})
			require.NoErrorf(t, err, "disable events: %v", events)
			// Client reconstruction and two exact GETs still cannot drain Node jobs.
			restarted, err := NewBackend(remapi.NewClientExt(c))
			require.NoError(t, err)
			samples, err := restarted.ObserveTarget(t.Context(), binding, v1candidate.VPNNativeTarget{})
			require.NoError(t, err)
			require.True(t, samples.ObservedFor(binding, v1candidate.VPNNativeTarget{}))
			once.Do(func() { close(release) })
			select {
			case <-drained:
			case <-time.After(5 * time.Second):
				t.Fatal("fixture Node jobs did not finish")
			}
			mu.Lock()
			physical, status, writes := nodeEnabled, u.Status, patches
			mu.Unlock()
			require.True(t, physical, "old ACTIVE resurrects Node access after newer DISABLED")
			require.Equal(t, remapi.UserItemInfoStatusDISABLED, status)
			require.Equal(t, 2, writes, "observation/restart cannot retry PATCH")
			_, driver := any(restarted).(v1candidate.VPNDriver)
			require.False(t, driver, "control-plane snapshots must never mint terminal completion")
		})
	}
}
