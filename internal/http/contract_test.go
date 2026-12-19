package http

import (
	tele "gopkg.in/telebot.v3"
	"net/http"
	"net/http/httptest"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/container"
	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/http/webhook"
	"strings"
	"testing"
)

type routeRecorder map[string]http.HandlerFunc

func (r routeRecorder) HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request)) {
	if _, exists := r[pattern]; exists {
		panic("duplicate route: " + pattern)
	}
	r[pattern] = h
}
func recordedRoutes() routeRecorder {
	routes := routeRecorder{}
	cfg := &config.Config{JWTAdminSecret: "contract-admin-secret", JWTUserSecret: "contract-user-secret"}
	registerHealthRoutes(routes, &container.Container{Config: cfg})
	registerWebRoutes(routes, &web.Handler{}, cfg)
	registerAdminRoutes(routes, &admin.Handler{}, cfg, nil)
	registerWebhookRoutes(routes, &webhook.Handler{}, &tele.Webhook{})
	return routes
}

// The production API route baseline is checked against CanonicalIngress. This
// legacy recorder remains here only for anonymous-access security assertions.
func TestPrivateRoutesRejectAnonymousRequests(t *testing.T) {
	capabilityRoutes := map[string]bool{
		"/api/admin/mfa/recovery/start":    true,
		"/api/admin/mfa/recovery/complete": true,
	}
	for pattern, handler := range recordedRoutes() {
		method, path, _ := strings.Cut(pattern, " ")
		private := strings.HasPrefix(path, "/api/user/") || (strings.HasPrefix(path, "/api/admin/") && path != "/api/admin/login" && path != "/api/admin/logout" && !capabilityRoutes[path])
		if !private {
			continue
		}
		t.Run(pattern, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler(response, httptest.NewRequest(method, path, nil))
			if response.Code != http.StatusUnauthorized {
				t.Fatalf("anonymous request returned %d", response.Code)
			}
		})
	}
}
