package v1candidate

import (
	"context"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCredentialHTTPStableOwnershipLostReplyAndSealedScope(t *testing.T) {
	var mu sync.Mutex
	creates := 0
	exists := false
	lost := true
	scope := CredentialProvisionScope{CommandID: id(33100), OwnerID: userA, RestoreEpoch: id(33101), IdentityID: id(33102), Mode: "ordinary", Epoch: 2}
	name, marker := provisionName(scope)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer synthetic-only" {
			w.WriteHeader(401)
			return
		}
		if r.Method == "GET" && !exists {
			w.WriteHeader(404)
			return
		}
		if r.Method == "POST" {
			creates++
			var v map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&v))
			require.Equal(t, "DISABLED", v["status"])
			require.Empty(t, v["activeInternalSquads"])
			require.Nil(t, v["externalSquadUuid"])
			require.EqualValues(t, 0, v["trafficLimitBytes"])
			exists = true
			if lost {
				lost = false
				conn, _, err := w.(http.Hijacker).Hijack()
				require.NoError(t, err)
				conn.Close()
				return
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{"id": int64(42), "username": name, "description": marker, "status": "DISABLED", "activeInternalSquads": []string{}, "externalSquadUuid": nil, "trafficLimitBytes": 0, "trafficLimitStrategy": "NO_RESET", "vlessUuid": "synthetic-private-not-returned"}})
	}))
	defer server.Close()
	cfg := CredentialHTTPConfig{Origin: server.URL, Client: server.Client(), Token: func(context.Context) (string, error) { return "synthetic-only", nil }, Now: func() time.Time { return time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC) }, DisabledTTL: time.Minute, Approve: func(context.Context, string) error { return nil }}
	p, err := NewRemnawaveCredentialProvisioner(cfg)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = p.EnsureDisabled(ctx, scope)
	require.ErrorIs(t, err, ErrVPNUnknown)
	// Fresh process/client resolves previous outcome, never repeats POST.
	restarted, err := NewRemnawaveCredentialProvisioner(cfg)
	require.NoError(t, err)
	result, err := restarted.EnsureDisabled(ctx, scope)
	require.NoError(t, err)
	require.Equal(t, "42", result.RemoteRef)
	require.Equal(t, 1, creates)
	require.NoError(t, restarted.VerifyDisabled(scope, result))
	require.Error(t, p.VerifyDisabled(scope, result), "proof not reusable across provider instances")
	other := scope
	other.OwnerID = userB
	_, err = restarted.EnsureDisabled(ctx, other)
	require.ErrorIs(t, err, ErrVPNStale, "native ownership marker binds owner and complete epoch scope")
	scope.Epoch++
	require.Error(t, restarted.VerifyDisabled(scope, result))
	raw, err := json.Marshal(result)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "synthetic-private")
	require.NotContains(t, string(raw), "seal")
}

func TestCredentialHTTPPanel347UsernameConflictResolvesOwnedUser(t *testing.T) {
	scope := CredentialProvisionScope{CommandID: id(33100), OwnerID: userA, RestoreEpoch: id(33101), IdentityID: id(33102), Mode: "bypass", Epoch: 1}
	name, marker := provisionName(scope)
	var requests []string
	var mu sync.Mutex
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		switch len(requests) {
		case 1:
			w.WriteHeader(http.StatusNotFound)
		case 2:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"errorCode":"A019"}`))
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{
				"id": 42, "username": name, "description": marker, "status": "DISABLED",
				"activeInternalSquads": []string{}, "externalSquadUuid": nil,
				"trafficLimitBytes": 1, "trafficLimitStrategy": "NO_RESET",
			}})
		}
	}))
	defer server.Close()
	p, err := NewRemnawaveCredentialProvisioner(CredentialHTTPConfig{
		Origin: server.URL, Client: server.Client(), Now: time.Now, DisabledTTL: time.Minute,
		Token:   func(context.Context) (string, error) { return "synthetic-only", nil },
		Approve: func(context.Context, string) error { return nil },
	})
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result, err := p.EnsureDisabled(ctx, scope)
	require.NoError(t, err)
	require.Equal(t, "42", result.RemoteRef)
	require.NoError(t, p.VerifyDisabled(scope, result))
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, []string{"GET /api/users/by-username/" + name, "POST /api/users", "GET /api/users/by-username/" + name}, requests)
	require.False(t, duplicatePanelUsername([]byte(`{"errorCode":"A020"}`)))
}
func TestCredentialHTTPRejectsForeignActiveAndRedirectWithoutCredentialLeak(t *testing.T) {
	for _, mode := range []string{"foreign", "active", "redirect"} {
		t.Run(mode, func(t *testing.T) {
			scope := CredentialProvisionScope{CommandID: id(33200), OwnerID: userA, RestoreEpoch: id(33201), IdentityID: id(33202), Mode: "bypass", Epoch: 2}
			name, marker := provisionName(scope)
			calls := 0
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if mode == "redirect" {
					w.Header().Set("Location", "https://evil.invalid/private")
					w.WriteHeader(302)
					return
				}
				state := "DISABLED"
				if mode == "active" {
					state = "ACTIVE"
				}
				if mode == "foreign" {
					marker = "not-ours"
				}
				json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{"id": 1, "username": name, "description": marker, "status": state, "activeInternalSquads": []string{}, "externalSquadUuid": nil}})
			}))
			defer server.Close()
			p, err := NewRemnawaveCredentialProvisioner(CredentialHTTPConfig{Origin: server.URL, Client: server.Client(), Token: func(context.Context) (string, error) { return "do-not-log-this-token", nil }, Now: func() time.Time { return time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC) }, DisabledTTL: time.Minute, Approve: func(context.Context, string) error { return nil }})
			require.NoError(t, err)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_, err = p.EnsureDisabled(ctx, scope)
			require.Error(t, err)
			require.NotContains(t, err.Error(), "do-not-log")
			require.NotContains(t, err.Error(), "evil.invalid")
			require.Equal(t, 1, calls)
		})
	}
	_, err := NewRemnawaveCredentialProvisioner(CredentialHTTPConfig{Origin: "https://bad.test/?url=secret"})
	require.Error(t, err)
	require.False(t, strings.Contains(ErrVPNUnknown.Error(), "token"))
}
