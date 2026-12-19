package web

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"

	"remnawave-fusion/internal/httputil"
)

func TestGetRealIP(t *testing.T) {
	t.Run("Извлечение IP из Cloudflare (CF-Connecting-IP)", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("CF-Connecting-IP", "203.0.113.195")

		ip := httputil.GetRealIP(req)
		assert.Equal(t, "127.0.0.1", ip)
	})

	t.Run("Извлечение IP из X-Real-IP за доверенным прокси", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = "10.0.0.1:1234"
		req.Header.Set("X-Real-IP", "198.51.100.1")

		var ip string
		httputil.TrustedProxyHeaders([]netip.Prefix{netip.MustParsePrefix("10.0.0.1/32")})(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			ip = httputil.GetRealIP(r)
		})).ServeHTTP(httptest.NewRecorder(), req)
		assert.Equal(t, "198.51.100.1", ip)
	})

	t.Run("Игнорирование поддельных заголовков при прямом подключении не из доверенного IP", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = "8.8.8.8:1234"
		req.Header.Set("X-Real-IP", "1.1.1.1")

		ip := httputil.GetRealIP(req)
		assert.Equal(t, "8.8.8.8", ip)
	})
}
