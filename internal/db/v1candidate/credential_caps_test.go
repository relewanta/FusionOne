package v1candidate

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCredentialHTTPModeCapsAndNoImplicitRepair(t *testing.T) {
	for _, mode := range []string{"ordinary", "bypass"} {
		t.Run(mode, func(t *testing.T) {
			s := CredentialProvisionScope{CommandID: id(33600), OwnerID: userA, RestoreEpoch: id(33601), IdentityID: id(33602), Mode: mode, Epoch: 1}
			name, marker := provisionName(s)
			exists, posts := false, 0
			limit := int64(0)
			if mode == "bypass" {
				limit = 1
			}
			response := map[string]any{"id": 42, "username": name, "description": marker, "status": "DISABLED", "activeInternalSquads": []string{}, "externalSquadUuid": nil, "trafficLimitBytes": limit, "trafficLimitStrategy": "NO_RESET"}
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" && !exists {
					w.WriteHeader(404)
					return
				}
				if r.Method == "POST" {
					posts++
					var body map[string]any
					require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
					require.EqualValues(t, limit, body["trafficLimitBytes"])
					require.Equal(t, "DISABLED", body["status"])
					require.Empty(t, body["activeInternalSquads"])
					exists = true
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"response": response})
			}))
			defer server.Close()
			p, err := NewRemnawaveCredentialProvisioner(CredentialHTTPConfig{Origin: server.URL, Client: server.Client(), Token: func(context.Context) (string, error) { return "local-only", nil }, Now: time.Now, DisabledTTL: time.Minute, Approve: func(context.Context, string) error { return nil }})
			require.NoError(t, err)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			v, err := p.EnsureDisabled(ctx, s)
			require.NoError(t, err)
			require.NoError(t, p.VerifyDisabled(s, v))
			require.Equal(t, "42", v.RemoteRef)
			_, err = p.EnsureDisabled(ctx, s)
			require.NoError(t, err)
			require.Equal(t, 1, posts)
			response["trafficLimitBytes"] = limit + 1
			_, err = p.EnsureDisabled(ctx, s)
			require.ErrorIs(t, err, ErrVPNStale)
			require.Equal(t, 1, posts, "mismatched old account is never silently changed or recreated")
		})
	}
}

func TestCredentialHTTPExpiredInitialRequiresExplicitOptIn(t *testing.T) {
	s := CredentialProvisionScope{CommandID: id(33700), OwnerID: userA, RestoreEpoch: id(33701), IdentityID: id(33702), Mode: "ordinary", Epoch: 1}
	name, marker := provisionName(s)
	calls := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		require.Equal(t, "GET", r.Method)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{"id": 42, "username": name, "description": marker, "status": "EXPIRED", "activeInternalSquads": []string{}, "externalSquadUuid": nil, "trafficLimitBytes": 0, "trafficLimitStrategy": "NO_RESET"}})
	}))
	defer server.Close()
	c := CredentialHTTPConfig{Origin: server.URL, Client: server.Client(), Token: func(context.Context) (string, error) { return "local-only", nil }, Now: time.Now, DisabledTTL: time.Minute, Approve: func(context.Context, string) error { return nil }}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	p, err := NewRemnawaveCredentialProvisioner(c)
	require.NoError(t, err)
	_, err = p.EnsureDisabled(ctx, s)
	require.ErrorIs(t, err, ErrVPNStale)
	c.AllowExpiredInitial = true
	p, err = NewRemnawaveCredentialProvisioner(c)
	require.NoError(t, err)
	v, err := p.EnsureDisabled(ctx, s)
	require.NoError(t, err)
	require.NoError(t, p.VerifyDisabled(s, v))
	require.Equal(t, 2, calls)
}
