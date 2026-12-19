package nativepanel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/entitlement"
)

func TestNativeSubscriptionTargetsIdentityIsolation(t *testing.T) {
	var reads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		reads.Add(1)
		u := fixtureUser()
		if strings.HasSuffix(req.URL.Path, "bypass_fixture") {
			u.ID, u.Username, u.ShortUuid = 43, "bypass_fixture", "PRIVATE-BYPASS"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"response": u})
	}))
	defer server.Close()
	client, err := remapi.NewClient(server.URL, remapi.StaticToken{Token: "LOCAL-ONLY"}, remapi.WithClient(server.Client()))
	require.NoError(t, err)
	reader, err := NewReader(remapi.NewClientExt(client))
	require.NoError(t, err)
	ordinary := entitlement.FeedIdentity{ID: uuid.NewString(), Mode: "ordinary", Epoch: 1, RemoteRef: "private/ordinary"}
	bypass := entitlement.FeedIdentity{ID: uuid.NewString(), Mode: "bypass", Epoch: 2, RemoteRef: "private/bypass"}
	bindings := map[entitlement.FeedIdentity]FeedBinding{
		ordinary: {Identity: ordinary, Panel: Binding{ID: 42, Username: "u_fixture", Mode: "ordinary"}},
		bypass:   {Identity: bypass, Panel: Binding{ID: 43, Username: "bypass_fixture", Mode: "bypass"}},
	}
	target, err := reader.SubscriptionTargets("https://panel.example.test/api/sub/", func(_ context.Context, id entitlement.FeedIdentity) (FeedBinding, error) { return bindings[id], nil })
	require.NoError(t, err)
	var wg sync.WaitGroup
	for range 8 {
		for _, id := range []entitlement.FeedIdentity{ordinary, bypass} {
			wg.Go(func() {
				value, e := target(t.Context(), id)
				require.NoError(t, e)
				key := "PRIVATE-SHORT-ID"
				if id == bypass {
					key = "PRIVATE-BYPASS"
				}
				require.Equal(t, "https://panel.example.test/api/sub/"+key, value)
			})
		}
	}
	wg.Wait()
	require.EqualValues(t, 16, reads.Load())
	for _, change := range []string{"epoch", "reference", "owner_identity", "mode"} {
		id := ordinary
		switch change {
		case "epoch":
			id.Epoch++
		case "reference":
			id.RemoteRef = bypass.RemoteRef
		case "owner_identity":
			id.ID = bypass.ID
		case "mode":
			id.Mode = "bypass"
		}
		value, e := target(t.Context(), id)
		require.ErrorIs(t, e, ErrBinding)
		require.Empty(t, value)
	}
	require.EqualValues(t, 16, reads.Load(), "rejected bindings cannot read Panel credentials")
	// A resolver returning a plausible but foreign binding is also rejected.
	foreign, err := reader.SubscriptionTargets("https://panel.example.test/api/sub", func(context.Context, entitlement.FeedIdentity) (FeedBinding, error) { return bindings[bypass], nil })
	require.NoError(t, err)
	value, err := foreign(t.Context(), ordinary)
	require.ErrorIs(t, err, ErrBinding)
	require.Empty(t, value)
	require.EqualValues(t, 16, reads.Load())
	for _, base := range []string{"http://panel.test/api/sub", "https://user:secret@panel.test/api/sub", "https://panel.test/sub?token=x", "https://panel.test/sub#fragment", "https://panel.test/a%2fb", "https://panel.test//sub"} {
		_, err := reader.SubscriptionTargets(base, func(context.Context, entitlement.FeedIdentity) (FeedBinding, error) { return FeedBinding{}, nil })
		require.ErrorIs(t, err, ErrBinding)
	}
}
