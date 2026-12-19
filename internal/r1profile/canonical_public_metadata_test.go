package r1profile

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCanonicalPublicMetadataSQLConfiguredOriginAndRevisionWithoutSecrets(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	initial := f.request("GET", "/api/web/config", "")
	require.Equal(t, 200, initial.Code)
	for _, c := range []struct{ input, want string }{
		{"https://public.example.test/path?tracking=private#fragment", "https://public.example.test/"},
		{"http://owned.example.test:8080/path", "http://owned.example.test:8080/"},
		{"https://user:private@public.example.test/", ""},
		{"javascript:private", ""},
		{"", ""},
	} {
		// Immutable production config is varied only in this sequential fixture;
		// no running scheduler, real domain or public publication is involved.
		f.auth.Config.LandingDomain = c.input
		response := f.request("GET", "/api/web/config", "")
		require.Equal(t, 200, response.Code)
		var body map[string]any
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
		if c.want == "" {
			require.NotContains(t, body, "landing_url")
			require.Equal(t, initial.Header().Get("ETag"), response.Header().Get("ETag"))
		} else {
			require.Equal(t, c.want, body["landing_url"])
			require.NotEqual(t, initial.Header().Get("ETag"), response.Header().Get("ETag"))
		}
		require.Equal(t, false, body["documents_ready"])
		require.Equal(t, false, body["trial_ready"])
		require.NotContains(t, response.Body.String(), "private")
		require.NotContains(t, response.Body.String(), "admin.example.test")
		require.NotContains(t, response.Body.String(), "my.example.test")
	}
}
