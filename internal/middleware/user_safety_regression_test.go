package middleware

import (
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/httputil"
	"strings"
	"testing"
)

func TestCrossSiteUserMutationRejected(t *testing.T) {
	cfg := &config.Config{UserDomain: "https://user.example.test", AdminDomain: "https://admin.example.test"}
	token, e := auth.GenerateUserJWT("test-only", uuid.New(), "")
	require.NoError(t, e)
	reached := false
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/user/pay", UserAuth("test-only", func(w http.ResponseWriter, r *http.Request) {
		var v map[string]any
		require.NoError(t, httputil.DecodeJSON(r, w, &v, 1024))
		reached = true
		w.WriteHeader(200)
	}))
	chain := CORS(cfg)(HostGuard(cfg)(SupportRequestSafety(cfg)(AdminRequestSafety(cfg)(mux))))
	r := httptest.NewRequest("POST", "https://user.example.test/api/user/pay", strings.NewReader(`{"tariff_id":"test"}`))
	r.Header.Set("Origin", "https://untrusted.example.org")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	r.Header.Set("Content-Type", "text/plain")
	r.AddCookie(&http.Cookie{Name: "user_token", Value: token})
	w := httptest.NewRecorder()
	chain.ServeHTTP(w, r)
	require.Equal(t, 403, w.Code)
	require.False(t, reached)
}
func TestSanitizedProxyIPWinsOverUntrustedCloudflareHeader(t *testing.T) {
	r := httptest.NewRequest("GET", "http://test/api/admin/login", nil)
	r.RemoteAddr = "172.18.0.3:1234"
	r.Header.Set("X-Real-IP", "198.51.100.10")
	r.Header.Set("CF-Connecting-IP", "203.0.113.99")
	httputil.TrustedProxyHeaders([]netip.Prefix{netip.MustParsePrefix("172.18.0.3/32")})(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		require.Equal(t, "198.51.100.10", httputil.GetRealIP(r))
	})).ServeHTTP(httptest.NewRecorder(), r)
}
