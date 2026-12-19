package middleware

import (
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"remnawave-fusion/internal/config"
	"strings"
	"testing"
)

func TestAdminRequestSafety(t *testing.T) {
	cases := []struct {
		name, origin, site, contentType, path, method string
		want                                          int
	}{
		{"same origin JSON", "https://admin.example.test", "same-origin", "application/json", "/api/admin/settings_save", "POST", 200},
		{"sibling origin denied", "https://evil.example.test", "same-site", "application/json", "/api/admin/settings_save", "POST", 403},
		{"cross site without origin denied", "", "cross-site", "application/json", "/api/admin/settings_save", "POST", 403},
		{"form login denied", "https://admin.example.test", "same-origin", "application/x-www-form-urlencoded", "/api/admin/login", "POST", 415},
		{"multipart support allowed", "https://admin.example.test", "same-origin", "multipart/form-data; boundary=test", "/api/admin/support/reply", "POST", 200},
		{"guide image upload allowed", "https://admin.example.test", "same-origin", "multipart/form-data; boundary=test", "/api/admin/guide-images", "POST", 200},
		{"guide image cross-site denied", "https://evil.example.test", "cross-site", "multipart/form-data; boundary=test", "/api/admin/guide-images", "POST", 403},
		{"multipart configuration denied", "https://admin.example.test", "same-origin", "multipart/form-data; boundary=test", "/api/admin/settings_save", "POST", 415},
		{"authenticated CLI allowed", "", "", "application/json", "/api/admin/set_devices", "POST", 200},
		{"non admin webhooks unaffected", "https://payment.example", "cross-site", "application/json", "/payment/webhook", "POST", 200},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(c.method, "https://admin.example.test"+c.path, strings.NewReader(`{}`))
			req.Header.Set("Origin", c.origin)
			req.Header.Set("Sec-Fetch-Site", c.site)
			req.Header.Set("Content-Type", c.contentType)
			rec := httptest.NewRecorder()
			called := false
			AdminRequestSafety(&config.Config{AdminDomain: "https://admin.example.test"})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true; w.WriteHeader(200) })).ServeHTTP(rec, req)
			require.Equal(t, c.want, rec.Code)
			require.Equal(t, c.want == 200, called)
			if strings.HasPrefix(c.path, "/api/admin/") {
				require.Contains(t, rec.Header().Get("Cache-Control"), "no-store")
			}
		})
	}
}
