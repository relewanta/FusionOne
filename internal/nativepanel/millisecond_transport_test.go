package nativepanel

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/stretchr/testify/require"
)

type testRoundTrip func(*http.Request) (*http.Response, error)

func (f testRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMillisecondTransportPreservesExactExpiry(t *testing.T) {
	expiry := time.Date(2031, 1, 2, 3, 4, 5, 123000000, time.UTC)
	calls := 0
	tx := MillisecondTransport{Base: testRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.Equal(t, `{"id":42,"expireAt":"2031-01-02T03:04:05.123Z","status":"ACTIVE"}`, string(body))
		require.EqualValues(t, len(body), r.ContentLength)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{}`)), Header: make(http.Header)}, nil
	})}
	request := func(ctx context.Context, path, body string) *http.Request {
		r, err := http.NewRequestWithContext(ctx, http.MethodPatch, "https://panel.test"+path, strings.NewReader(body))
		require.NoError(t, err)
		return r
	}
	body := `{"id":42,"expireAt":"2031-01-02T03:04:05Z","status":"ACTIVE"}`
	_, err := tx.RoundTrip(request(withExactExpiry(t.Context(), expiry), "/api/users", body))
	require.NoError(t, err)
	_, err = tx.RoundTrip(request(withExactExpiry(t.Context(), expiry.Add(time.Microsecond)), "/api/users", body))
	require.ErrorIs(t, err, ErrTarget)
	_, err = tx.RoundTrip(request(withExactExpiry(t.Context(), expiry), "/api/other", body))
	require.ErrorIs(t, err, ErrTarget)
	_, err = tx.RoundTrip(request(withExactExpiry(t.Context(), expiry), "/api/users", strings.Replace(body, "05Z", "06Z", 1)))
	require.ErrorIs(t, err, ErrTarget)
	require.Equal(t, 1, calls)
}

func TestMillisecondBackendSendsSDKFractionWithoutRounding(t *testing.T) {
	u := fixtureUser()
	u.ExpireAt = u.ExpireAt.Add(123 * time.Millisecond)
	patches := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPatch {
			patches++
			var payload struct {
				Expiry string `json:"expireAt"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
			require.Equal(t, u.ExpireAt.Format(time.RFC3339Nano), payload.Expiry)
		}
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"response": u}))
	}))
	defer server.Close()
	client := server.Client()
	client.Transport = MillisecondTransport{Base: client.Transport}
	sdk, err := remapi.NewClient(server.URL, remapi.StaticToken{Token: "LOCAL-ONLY"}, remapi.WithClient(client))
	require.NoError(t, err)
	b, err := NewMillisecondBackend(remapi.NewClientExt(sdk))
	require.NoError(t, err)
	target := targetFor(u)
	_, err = b.Apply(t.Context(), Binding{ID: u.ID, Username: u.Username, Mode: "bypass"}, target)
	require.NoError(t, err)
	badExpiry := u.ExpireAt.Add(time.Microsecond)
	target.Expiry = &badExpiry
	_, err = b.Apply(t.Context(), Binding{ID: u.ID, Username: u.Username, Mode: "bypass"}, target)
	require.ErrorIs(t, err, ErrTarget)
	require.Equal(t, 1, patches)
}
