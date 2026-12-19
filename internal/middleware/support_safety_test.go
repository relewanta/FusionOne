package middleware

import (
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"remnawave-fusion/internal/config"
	"strings"
	"testing"
)

func TestSupportRequestSafety(t *testing.T) {
	cfg := &config.Config{UserDomain: "https://account.example.test", MiniAppURL: "https://app.example.test/app"}
	for _, tc := range []struct {
		name, path, origin, content string
		want                        int
	}{
		{"account", "/api/user/support/read", "https://account.example.test", "application/json", 204},
		{"Mini App", "/api/user/support/read", "https://app.example.test", "application/json", 204},
		{"foreign JSON", "/api/user/support/read", "https://evil.test", "application/json", 403},
		{"foreign form", "/api/user/support/messages", "https://evil.test", "multipart/form-data; boundary=x", 403},
		{"same-site simple form", "/api/user/support/read", "https://account.example.test", "application/x-www-form-urlencoded", 415},
		{"attachment", "/api/user/support/messages", "https://app.example.test", "multipart/form-data; boundary=x", 204},
		{"webhook unaffected", "/payment/webhook", "https://evil.test", "application/json", 204},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "https://account.example.test"+tc.path, strings.NewReader("{}"))
			req.Header.Set("Origin", tc.origin)
			req.Header.Set("Content-Type", tc.content)
			rec := httptest.NewRecorder()
			SupportRequestSafety(cfg)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })).ServeHTTP(rec, req)
			require.Equal(t, tc.want, rec.Code)
		})
	}
}
