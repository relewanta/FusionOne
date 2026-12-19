package nativepanel

import (
	"context"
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

func fixtureUser() remapi.UserItemInfo {
	return remapi.UserItemInfo{ID: 42, Username: "u_fixture", ShortUuid: "PRIVATE-SHORT-ID", Status: remapi.UserItemInfoStatusACTIVE, TrafficLimitStrategy: remapi.UserItemInfoTrafficLimitStrategyNORESET, TrafficLimitBytes: 1000, ExpireAt: time.Date(2028, 3, 30, 0, 0, 0, 0, time.UTC), CreatedAt: time.Date(2028, 3, 1, 0, 0, 0, 0, time.UTC), UpdatedAt: time.Date(2028, 3, 1, 0, 0, 0, 0, time.UTC), VlessUuid: uuid.New(), Email: remapi.NilString{Null: true}, TelegramId: remapi.NilInt{Null: true}, Tag: remapi.NilString{Null: true}, Description: remapi.NilString{Null: true}, HwidDeviceLimit: remapi.NilInt{Value: 3}, ExternalSquadUuid: remapi.NilUUID{Null: true}, LastTrafficResetAt: remapi.NilDateTime{Null: true}, SubRevokedAt: remapi.NilDateTime{Null: true}, UserTraffic: remapi.UserTrafficItem{}, ActiveInternalSquads: []remapi.ActiveInternalSquad{{UUID: uuid.MustParse("40000000-0000-4000-8000-000000000001")}}}
}
func targetFor(u remapi.UserItemInfo) v1candidate.VPNNativeTarget {
	devices, limit := int64(u.HwidDeviceLimit.Value), int64(u.TrafficLimitBytes)
	return v1candidate.VPNNativeTarget{Enabled: true, Devices: &devices, Expiry: &u.ExpireAt, Squads: []string{u.ActiveInternalSquads[0].UUID.String()}, TrafficLimitBytes: &limit, TrafficStrategy: "NO_RESET"}
}

func TestNativePanelSDKAbsolutePlanWireAndStrictObservations(t *testing.T) {
	remote := fixtureUser()
	var mu sync.Mutex
	var packets []map[string]any
	fail := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		require.Equal(t, "Bearer LOCAL-SDK-TOKEN", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		if fail {
			w.WriteHeader(500)
			fmt.Fprint(w, `{"private":"LOCAL-SDK-TOKEN PRIVATE-SHORT-ID"}`)
			return
		}
		if r.Method == "PATCH" {
			var p map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&p))
			packets = append(packets, p)
		} else {
			require.Equal(t, "GET", r.Method)
			require.Contains(t, r.URL.Path, "u_fixture")
		}
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"response": remote}))
	}))
	defer server.Close()
	client, err := remapi.NewClient(server.URL, remapi.StaticToken{Token: "LOCAL-SDK-TOKEN"}, remapi.WithClient(server.Client()))
	require.NoError(t, err)
	ext := remapi.NewClientExt(client)
	reader, err := NewReader(ext)
	require.NoError(t, err)
	binding := Binding{ID: 42, Username: "u_fixture", Mode: "bypass"}
	target := targetFor(remote)
	body, err := BuildUpdate(binding, target)
	require.NoError(t, err)
	_, err = ext.Users().UpdateUser(t.Context(), body)
	require.NoError(t, err)
	mu.Lock()
	require.Len(t, packets, 1)
	require.Equal(t, float64(1000), packets[0]["trafficLimitBytes"])
	require.Equal(t, "NO_RESET", packets[0]["trafficLimitStrategy"])
	require.Equal(t, "ACTIVE", packets[0]["status"])
	require.Equal(t, float64(3), packets[0]["hwidDeviceLimit"])
	mu.Unlock()
	observation, err := reader.Observe(t.Context(), binding)
	require.NoError(t, err)
	require.True(t, observation.Matches(binding, target))
	_, isDriver := any(reader).(v1candidate.VPNDriver)
	require.False(t, isDriver, "GET/matching target must not become a terminal-capable VPNDriver")
	serialized, err := json.Marshal(observation)
	require.NoError(t, err)
	require.Equal(t, "{}", string(serialized))
	require.NotContains(t, fmt.Sprintf("%#v %#v", reader, observation), "PRIVATE-SHORT-ID")
	for _, change := range []string{"nullable_cap", "reused_name", "limited", "precision", "quota", "squad"} {
		t.Run(change, func(t *testing.T) {
			mu.Lock()
			remote = fixtureUser()
			switch change {
			case "nullable_cap":
				remote.HwidDeviceLimit = remapi.NilInt{Null: true}
			case "reused_name":
				remote.ID = 43
			case "limited":
				remote.Status = remapi.UserItemInfoStatus("LIMITED")
			case "precision":
				remote.ExpireAt = remote.ExpireAt.Add(time.Millisecond)
			case "quota":
				remote.TrafficLimitBytes = 0
			case "squad":
				remote.ActiveInternalSquads[0].UUID = uuid.New()
			}
			mu.Unlock()
			o, e := reader.Observe(t.Context(), binding)
			if change == "reused_name" {
				require.ErrorIs(t, e, ErrBinding)
			} else {
				require.NoError(t, e)
				require.False(t, o.Matches(binding, target))
			}
		})
	}
	mu.Lock()
	remote = fixtureUser()
	mu.Unlock()
	body, err = BuildUpdate(binding, v1candidate.VPNNativeTarget{})
	require.NoError(t, err)
	_, err = ext.Users().UpdateUser(t.Context(), body)
	require.NoError(t, err)
	mu.Lock()
	disabled := packets[len(packets)-1]
	mu.Unlock()
	require.Equal(t, "DISABLED", disabled["status"])
	for _, key := range []string{"hwidDeviceLimit", "trafficLimitBytes", "trafficLimitStrategy", "expireAt", "activeInternalSquads", "username", "shortUuid", "vlessUuid"} {
		require.NotContains(t, disabled, key, "disabled must not change caps/credentials or send an unlimited zero")
	}
	mu.Lock()
	fail = true
	mu.Unlock()
	_, err = reader.Observe(context.Background(), binding)
	require.ErrorIs(t, err, ErrObservation)
	require.NotContains(t, err.Error(), "LOCAL-SDK-TOKEN")
}

func TestNativePanelPlansRejectUnsafeOrIncompleteTargets(t *testing.T) {
	u := fixtureUser()
	b := Binding{ID: 42, Username: "u_fixture", Mode: "bypass"}
	base := targetFor(u)
	for _, change := range []string{"zero_quota", "unsafe_integer", "reset", "missing_expiry", "missing_cap", "duplicate_squad"} {
		t.Run(change, func(t *testing.T) {
			target := base
			switch change {
			case "zero_quota":
				n := int64(0)
				target.TrafficLimitBytes = &n
			case "unsafe_integer":
				n := int64(1 << 53)
				target.TrafficLimitBytes = &n
			case "reset":
				target.TrafficStrategy = "DAY"
			case "missing_expiry":
				target.Expiry = nil
			case "missing_cap":
				target.Devices = nil
			case "duplicate_squad":
				target.Squads = []string{base.Squads[0], base.Squads[0]}
			}
			_, err := BuildUpdate(b, target)
			require.ErrorIs(t, err, ErrTarget)
		})
	}
	b.Mode = "ordinary"
	_, err := BuildUpdate(b, base)
	require.ErrorIs(t, err, ErrTarget)
	base.TrafficLimitBytes = nil
	base.TrafficStrategy = ""
	plan, err := BuildUpdate(b, base)
	require.NoError(t, err)
	require.False(t, plan.TrafficLimitBytes.Set, "ordinary projection may not silently reset a native counter")
	require.False(t, plan.TrafficLimitStrategy.Set)
	for _, name := range []string{"", strings.Repeat("x", 65), "user/other"} {
		b.Username = name
		_, err = BuildUpdate(b, base)
		require.ErrorIs(t, err, ErrBinding)
	}
	zero := Observation{}
	require.False(t, zero.Matches(b, base))
}
