package nativepanel

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/db/v1candidate"
)

func TestNativePanelConcreteBackendUnknownAndBindings(t *testing.T) {
	u := fixtureUser()
	var mu sync.Mutex
	patches, gets := 0, 0
	mode := "ok"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "PATCH" {
			patches++
			var body map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			require.Equal(t, map[string]any{"id": float64(u.ID), "status": "DISABLED"}, body)
			if mode == "lost" {
				w.WriteHeader(502)
				fmt.Fprint(w, `PRIVATE-SHORT-ID`)
				return
			}
			if mode == "mismatch" {
				fmt.Fprint(w, `{}`)
				return
			}
			u.Status = remapi.UserItemInfoStatusDISABLED
		} else {
			gets++
		}
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"response": u}))
	}))
	defer server.Close()
	c, err := remapi.NewClient(server.URL, remapi.StaticToken{Token: "LOCAL-ONLY"}, remapi.WithClient(server.Client()))
	require.NoError(t, err)
	b, err := NewBackend(remapi.NewClientExt(c))
	require.NoError(t, err)
	binding := Binding{ID: u.ID, Username: u.Username, Mode: "ordinary"}
	o, err := b.Apply(t.Context(), binding, v1candidate.VPNNativeTarget{})
	require.NoError(t, err)
	require.True(t, o.Matches(binding, v1candidate.VPNNativeTarget{}))
	_, driver := any(b).(v1candidate.VPNDriver)
	require.False(t, driver)
	for _, m := range []string{"lost", "mismatch"} {
		mu.Lock()
		mode = m
		before := patches
		mu.Unlock()
		_, err = b.Apply(t.Context(), binding, v1candidate.VPNNativeTarget{})
		mu.Lock()
		require.ErrorIs(t, err, ErrWriteUnknown)
		require.Equal(t, before+1, patches, "never retry uncertain writes")
		mu.Unlock()
		require.NotContains(t, err.Error(), "PRIVATE")
	}
	mu.Lock()
	before := patches
	mu.Unlock()
	bad := binding
	bad.ID++
	_, err = b.Apply(t.Context(), bad, v1candidate.VPNNativeTarget{})
	require.ErrorIs(t, err, ErrBinding)
	_, err = b.Apply(t.Context(), binding, v1candidate.VPNNativeTarget{Enabled: true})
	require.ErrorIs(t, err, ErrTarget)
	mu.Lock()
	require.Equal(t, before, patches)
	require.Positive(t, gets)
	mu.Unlock()
}

func TestNativeBypassDisableRequestsOwnedConnectionDropAndFailsClosed(t *testing.T) {
	for _, dropStatus := range []int{http.StatusAccepted, http.StatusBadGateway} {
		for _, clearGroupsOnDisable := range []bool{false, true} {
			t.Run(fmt.Sprintf("drop_status_%d_clear_groups_%t", dropStatus, clearGroupsOnDisable), func(t *testing.T) {
				u := fixtureUser()
				squadUUID := u.ActiveInternalSquads[0].UUID
				var events []string
				nodeOne := uuid.MustParse("11111111-1111-4111-8111-111111111111")
				nodeTwo := uuid.MustParse("22222222-2222-4222-8222-222222222222")
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					switch {
					case r.Method == http.MethodGet && r.URL.Path == "/api/users/by-username/"+u.Username:
						events = append(events, "read")
						_ = json.NewEncoder(w).Encode(map[string]any{"response": u})
					case r.Method == http.MethodPatch && r.URL.Path == "/api/users":
						events = append(events, "disable")
						var body map[string]any
						require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
						require.Equal(t, map[string]any{"id": float64(u.ID), "status": "DISABLED"}, body)
						responseUser := u
						responseUser.Status = remapi.UserItemInfoStatusDISABLED
						if clearGroupsOnDisable {
							responseUser.ActiveInternalSquads = nil
						}
						_ = json.NewEncoder(w).Encode(map[string]any{"response": responseUser})
					case r.Method == http.MethodGet && r.URL.Path == "/api/internal-squads/"+squadUUID.String()+"/accessible-nodes":
						events = append(events, "accessible_nodes")
						_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{
							"squadUuid": squadUUID.String(),
							"accessibleNodes": []any{
								map[string]any{"uuid": nodeOne.String(), "nodeName": "node-one", "countryCode": "", "configProfileUuid": "33333333-3333-4333-8333-333333333333", "configProfileName": "owned", "activeInbounds": []string{}},
								map[string]any{"uuid": nodeTwo.String(), "nodeName": "node-two", "countryCode": "", "configProfileUuid": "44444444-4444-4444-8444-444444444444", "configProfileName": "owned", "activeInbounds": []string{}},
							},
						}})
					case r.Method == http.MethodPost && r.URL.Path == "/api/connections/drop":
						events = append(events, "drop")
						var body map[string]any
						require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
						require.Equal(t, map[string]any{
							"dropBy":      map[string]any{"by": "userIds", "userIds": []any{float64(u.ID)}},
							"targetNodes": map[string]any{"target": "specificNodes", "nodeUuids": []any{nodeOne.String(), nodeTwo.String()}},
						}, body, "drop request is restricted to the exact Panel user and explicit stock nodes")
						w.WriteHeader(dropStatus)
					default:
						http.NotFound(w, r)
					}
				}))
				defer server.Close()
				client, err := remapi.NewClient(server.URL, remapi.StaticToken{Token: "LOCAL-ONLY"}, remapi.WithClient(server.Client()))
				require.NoError(t, err)
				backend, err := NewBackend(remapi.NewClientExt(client))
				require.NoError(t, err)
				binding := Binding{ID: u.ID, Username: u.Username, Mode: "bypass"}
				observation, err := backend.Apply(t.Context(), binding, v1candidate.VPNNativeTarget{})
				if dropStatus == http.StatusAccepted && !clearGroupsOnDisable {
					require.NoError(t, err)
					require.True(t, observation.Matches(binding, v1candidate.VPNNativeTarget{}))
				} else {
					require.ErrorIs(t, err, ErrWriteUnknown, "an invalid Panel response or failed connection-drop cannot become a successful disable receipt")
				}
				require.Equal(t, []string{"read", "disable", "accessible_nodes", "drop"}, events, "disable must be observed before the scope-bound drop is queued")
			})
		}
	}
}

func fixtureNode(id uuid.UUID) remapi.NodeDataItem {
	return remapi.NodeDataItem{
		UUID: id, ID: 1, Name: "owned-test-node", Address: "127.0.0.1",
		Tags: []string{}, IntegrationUuids: []uuid.UUID{}, Ips: []remapi.Ips{},
		ConfigProfile: remapi.ConfigProfileItem{ActiveInbounds: []remapi.Inbound{}},
		CreatedAt:     time.Unix(1, 0).UTC(), UpdatedAt: time.Unix(1, 0).UTC(),
	}
}

func TestNativeAlreadyDisabledBypassDoesNotRequireSquadForDrop(t *testing.T) {
	u := fixtureUser()
	u.Status = remapi.UserItemInfoStatusDISABLED
	u.ActiveInternalSquads = []remapi.ActiveInternalSquad{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/users/by-username/"+u.Username:
			_ = json.NewEncoder(w).Encode(map[string]any{"response": u})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/users":
			_ = json.NewEncoder(w).Encode(map[string]any{"response": u})
		default:
			t.Errorf("unexpected Panel request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := remapi.NewClient(server.URL, remapi.StaticToken{Token: "LOCAL-ONLY"}, remapi.WithClient(server.Client()))
	require.NoError(t, err)
	backend, err := NewBackend(remapi.NewClientExt(client))
	require.NoError(t, err)
	binding := Binding{ID: u.ID, Username: u.Username, Mode: "bypass"}
	observation, err := backend.Apply(t.Context(), binding, v1candidate.VPNNativeTarget{})
	require.NoError(t, err, "initial disabled provisioning has no existing stream to drop")
	require.True(t, observation.Matches(binding, v1candidate.VPNNativeTarget{}))
}

func TestNativePanelExpiredAndLimitedUsersUseDisableActionExactlyOnce(t *testing.T) {
	for _, status := range []remapi.UserItemInfoStatus{remapi.UserItemInfoStatusEXPIRED, remapi.UserItemInfoStatusLIMITED} {
		t.Run(string(status), func(t *testing.T) {
			testNativePanelDisableAction(t, status)
		})
	}
}

func testNativePanelDisableAction(t *testing.T, status remapi.UserItemInfoStatus) {
	t.Helper()
	u := fixtureUser()
	u.Status = status
	var mu sync.Mutex
	patches, actions := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet:
		case r.Method == http.MethodPatch:
			patches++
			// Panel returns 200 and preserves this status.
		case r.Method == http.MethodPost && r.URL.Path == "/api/users/42/actions/disable":
			actions++
			u.Status = remapi.UserItemInfoStatusDISABLED
		default:
			http.Error(w, "unexpected request", http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"response": u})
	}))
	defer server.Close()
	c, err := remapi.NewClient(server.URL, remapi.StaticToken{Token: "LOCAL-ONLY"}, remapi.WithClient(server.Client()))
	require.NoError(t, err)
	b, err := NewBackend(remapi.NewClientExt(c))
	require.NoError(t, err)
	binding := Binding{ID: 42, Username: u.Username, Mode: "ordinary"}
	o, err := b.Apply(t.Context(), binding, v1candidate.VPNNativeTarget{})
	require.NoError(t, err)
	require.True(t, o.Matches(binding, v1candidate.VPNNativeTarget{}))
	require.Zero(t, patches)
	require.Equal(t, 1, actions, "one native disable action")
}

func TestNativePanelCredentialAndHardwareIsolation(t *testing.T) {
	u := fixtureUser()
	var mu sync.Mutex
	h := remapi.HwidDevicesResponse{Response: remapi.HwidDevicesQuery{Total: 1, Devices: []remapi.Device{{Hwid: "PRIVATE-HWID", UserId: u.ID, Platform: remapi.NilString{Null: true}, OsVersion: remapi.NilString{Null: true}, DeviceModel: remapi.NilString{Null: true}, UserAgent: remapi.NilString{Null: true}, RequestIp: remapi.NilString{Null: true}, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}}}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "hwid") {
			require.Equal(t, "/api/hwid/devices/42", r.URL.Path)
			require.NoError(t, json.NewEncoder(w).Encode(h))
			return
		}
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"response": u}))
	}))
	defer server.Close()
	c, err := remapi.NewClient(server.URL, remapi.StaticToken{Token: "LOCAL"}, remapi.WithClient(server.Client()))
	require.NoError(t, err)
	r, err := NewReader(remapi.NewClientExt(c))
	require.NoError(t, err)
	b := Binding{ID: u.ID, Username: u.Username, Mode: "ordinary"}
	creds, err := r.ReadCredentials(t.Context(), b)
	require.NoError(t, err)
	require.True(t, creds.BoundTo(b))
	require.Equal(t, u.VlessUuid, creds.VLESS())
	require.Equal(t, u.ShortUuid, creds.SubscriptionKey())
	snapshot, err := r.ReadHardware(t.Context(), b)
	require.NoError(t, err)
	require.Equal(t, 1, snapshot.Count())
	require.True(t, snapshot.Contains(b, "PRIVATE-HWID"))
	require.False(t, snapshot.Contains(b, "OTHER"))
	other := b
	other.Mode = "bypass"
	require.False(t, creds.BoundTo(other))
	require.False(t, snapshot.Contains(other, "PRIVATE-HWID"))
	for _, value := range []any{creds, snapshot, r} {
		raw, err := json.Marshal(value)
		require.NoError(t, err)
		require.Equal(t, "{}", string(raw))
		require.NotContains(t, fmt.Sprintf("%v %#v", value, value), "PRIVATE")
	}
	mu.Lock()
	h.Response.Devices[0].UserId++
	mu.Unlock()
	_, err = r.ReadHardware(t.Context(), b)
	require.ErrorIs(t, err, ErrBinding)
	mu.Lock()
	h.Response.Devices[0].UserId = u.ID
	h.Response.Total = 2
	mu.Unlock()
	_, err = r.ReadHardware(t.Context(), b)
	require.ErrorIs(t, err, ErrObservation)
	mu.Lock()
	u.ShortUuid = "../../PRIVATE"
	mu.Unlock()
	_, err = r.ReadCredentials(t.Context(), b)
	require.ErrorIs(t, err, ErrObservation)
}
