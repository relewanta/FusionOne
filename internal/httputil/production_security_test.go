package httputil

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestJSONRequiresOneCompleteDocument(t *testing.T) {
	for _, body := range []string{`{"value":1} {"value":2}`, `{"value":1}garbage`, `{"value":1}` + strings.Repeat(" ", 128)} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		var value map[string]int
		require.Error(t, DecodeJSON(r, httptest.NewRecorder(), &value, 64), body)
	}
	r := httptest.NewRequest("POST", "/", strings.NewReader("{\"value\":1}\n \t"))
	var value map[string]int
	require.NoError(t, DecodeJSON(r, httptest.NewRecorder(), &value, 64))
	require.Equal(t, 1, value["value"])
}

func TestConfiguredProxyPolicyAndForwardedChain(t *testing.T) {
	policy := []netip.Prefix{netip.MustParsePrefix("172.30.247.10/32"), netip.MustParsePrefix("10.0.0.0/24")}
	for _, tc := range []struct{ name, remote, real, forwarded, want string }{
		{"trusted frontend", "172.30.247.10:1000", "198.51.100.10", "", "198.51.100.10"},
		{"different container", "172.30.247.11:1000", "198.51.100.10", "", "172.30.247.11"},
		{"public direct client", "203.0.113.9:1000", "198.51.100.10", "", "203.0.113.9"},
		{"trusted chain", "172.30.247.10:1000", "", "198.51.100.10, 10.0.0.20", "198.51.100.10"},
		{"closest untrusted hop", "172.30.247.10:1000", "", "198.51.100.99, 203.0.113.8, 10.0.0.20", "203.0.113.8"},
		{"invalid hop", "172.30.247.10:1000", "", "198.51.100.99, unknown", "172.30.247.10"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = tc.remote
			r.Header.Set("X-Real-IP", tc.real)
			r.Header.Set("X-Forwarded-For", tc.forwarded)
			TrustedProxyHeaders(policy)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				require.Equal(t, tc.want, GetRealIP(r))
			})).ServeHTTP(httptest.NewRecorder(), r)
		})
	}
}

func TestPrivateNetworkDoesNotAutomaticallyAuthorizeProxyHeaders(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.20.30.40:1234"
	r.Header.Set("X-Real-IP", "198.51.100.10")
	r.Header.Set("X-Forwarded-For", "198.51.100.20")
	require.Equal(t, "10.20.30.40", GetRealIP(r))
}
