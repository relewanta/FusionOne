package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestRemnawaveBypassPanelAdapter(t *testing.T) {
	var sent map[string]interface{}
	missing := true
	remote := remapi.UserItemInfo{ID: 42, Username: "bp_test", ShortUuid: "testshort", Status: remapi.UserItemInfoStatusACTIVE, TrafficLimitStrategy: remapi.UserItemInfoTrafficLimitStrategyNORESET, TrafficLimitBytes: 10000000000, ExpireAt: time.Now().Add(time.Hour), CreatedAt: time.Now(), UpdatedAt: time.Now(), VlessUuid: uuid.New(), Email: remapi.NilString{Null: true}, TelegramId: remapi.NilInt{Null: true}, Tag: remapi.NilString{Null: true}, Description: remapi.NilString{Null: true}, HwidDeviceLimit: remapi.NilInt{Value: 3}, ExternalSquadUuid: remapi.NilUUID{Null: true}, LastTrafficResetAt: remapi.NilDateTime{Null: true}, SubRevokedAt: remapi.NilDateTime{Null: true}, UserTraffic: remapi.UserTrafficItem{UsedTrafficBytes: 123, LifetimeUsedTrafficBytes: 456}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "GET" && missing {
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"message":"Not found","statusCode":404}`))
			return
		}
		if r.Method != "GET" {
			require.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
			missing = false
		}
		require.NoError(t, json.NewEncoder(w).Encode(map[string]interface{}{"response": &remote}))
	}))
	defer server.Close()
	client, err := remapi.NewClient(server.URL, remapi.StaticToken{Token: "test-only"}, remapi.WithClient(server.Client()))
	require.NoError(t, err)
	panel := &RemnawaveBypassPanel{Client: remapi.NewClientExt(client)}
	ctx := context.Background()
	_, err = panel.User(ctx, "bp_test")
	require.ErrorIs(t, err, sql.ErrNoRows)
	state := BypassPanelState{Username: "bp_test", ShortUUID: "testshort", LimitBytes: 10000000000, ExpireAt: remote.ExpireAt, Devices: 3, SquadIDs: []uuid.UUID{uuid.New()}, Active: true}
	user, err := panel.Create(ctx, state)
	require.NoError(t, err)
	require.Equal(t, int64(456), user.LifetimeBytes)
	require.Equal(t, "ACTIVE", user.Status)
	require.Equal(t, int64(10000000000), user.LimitBytes)
	require.Equal(t, "NO_RESET", user.TrafficLimitStrategy)
	require.Equal(t, 3, user.Devices)
	require.Equal(t, "NO_RESET", sent["trafficLimitStrategy"])
	require.Equal(t, "ACTIVE", sent["status"])
	require.Equal(t, float64(10000000000), sent["trafficLimitBytes"])
	state.Active = false
	require.NoError(t, panel.Update(ctx, 42, state))
	require.Equal(t, "DISABLED", sent["status"])
}

func TestBypassProjectionMatchesNativeStateWithoutReactivation(t *testing.T) {
	expiry := time.Now().UTC().Truncate(time.Second).Add(123456 * time.Microsecond)
	first, second := uuid.New(), uuid.New()
	remote := &BypassPanelUser{Status: "ACTIVE", TrafficLimitStrategy: "NO_RESET", LimitBytes: 100, ExpireAt: expiry.Truncate(time.Millisecond), Devices: 3, SquadIDs: []uuid.UUID{second, first}}
	desired := BypassPanelState{Active: true, LimitBytes: 100, ExpireAt: expiry, Devices: 3, SquadIDs: []uuid.UUID{first, second}}
	require.True(t, bypassProjectionMatches(remote, desired), "API millisecond dates and squad order must not cause ACTIVE writes every poll")
	remote.Status = "LIMITED"
	require.False(t, bypassProjectionMatches(remote, desired))
	remote.Status = "DISABLED"
	desired.Active = false
	require.True(t, bypassProjectionMatches(remote, desired))
	desired.LimitBytes = 150
	require.False(t, bypassProjectionMatches(remote, desired), "A new quota must still be applied")
}
