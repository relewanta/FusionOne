package nativepanel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/stretchr/testify/require"
)

func TestNativeHWIDPrunePreservesRegisteredAndScopesDeletes(t *testing.T) {
	for _, scenario := range []string{"success", "foreign_device", "delete_failure"} {
		t.Run(scenario, func(t *testing.T) {
			u := fixtureUser()
			var mu sync.Mutex
			writes := 0
			device := func(h string) remapi.Device {
				return remapi.Device{Hwid: h, UserId: u.ID, Platform: remapi.NilString{Null: true}, OsVersion: remapi.NilString{Null: true}, DeviceModel: remapi.NilString{Null: true}, UserAgent: remapi.NilString{Null: true}, RequestIp: remapi.NilString{Null: true}, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
			}
			devices := []remapi.Device{device("kept-native"), device("revoked-native")}
			if scenario == "foreign_device" {
				devices[1].UserId++
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				if r.Method == "POST" {
					writes++
					require.Equal(t, "/api/hwid/devices/delete", r.URL.Path)
					var body remapi.DeleteUserHwidDeviceBody
					require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
					require.Equal(t, u.ID, body.UserId)
					require.Equal(t, "revoked-native", body.Hwid)
					if scenario == "delete_failure" {
						w.WriteHeader(500)
						w.Write([]byte(`{"message":"fixture failure"}`))
						return
					}
					devices = devices[:1]
				}
				if strings.Contains(r.URL.Path, "hwid") {
					json.NewEncoder(w).Encode(remapi.HwidDevicesResponse{Response: remapi.HwidDevicesQuery{Total: len(devices), Devices: devices}})
					return
				}
				json.NewEncoder(w).Encode(map[string]any{"response": u})
			}))
			defer server.Close()
			client, err := remapi.NewClient(server.URL, remapi.StaticToken{Token: "LOCAL"}, remapi.WithClient(server.Client()))
			require.NoError(t, err)
			backend, err := NewBackend(remapi.NewClientExt(client))
			require.NoError(t, err)
			binding := Binding{ID: u.ID, Username: u.Username, Mode: "ordinary"}
			require.ErrorIs(t, backend.PruneHardware(context.Background(), binding, []string{"not-a-hash"}), ErrBinding)
			sum := sha256.Sum256([]byte("kept-native"))
			err = backend.PruneHardware(t.Context(), binding, []string{hex.EncodeToString(sum[:])})
			if scenario == "success" {
				require.NoError(t, err)
				require.NoError(t, backend.PruneHardware(t.Context(), binding, []string{hex.EncodeToString(sum[:])}))
			} else {
				require.Error(t, err)
			}
			mu.Lock()
			defer mu.Unlock()
			if scenario == "foreign_device" {
				require.Zero(t, writes)
			} else {
				require.Equal(t, 1, writes, "single deletion; no transport retry")
			}
		})
	}
}
