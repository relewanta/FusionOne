package http

import (
	"errors"
	"net/http"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/http/webhook"
	appMiddleware "remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
)

// R1Routes reuses the actual route table and request safety layers. The caller
// must install the restore gate outside this entire handler before serving it.
// It neither opens a listener nor registers production webhooks/workers.
func R1Routes(cfg *config.Config, repo *repository.Repository, w *web.Handler, a *admin.Handler) http.Handler {
	mux := http.NewServeMux()
	registerWebRoutes(mux, w, cfg)
	registerAdminRoutes(mux, a, cfg, repo.AdminUser)
	h := appMiddleware.CORS(cfg)(appMiddleware.HostGuard(cfg)(appMiddleware.SupportRequestSafety(cfg)(appMiddleware.AdminRequestSafety(cfg)(mux))))
	return appMiddleware.SessionSafety(cfg, repo)(h)
}

// R1WebhookRoutes exposes the actual payment route table for explicitly bound
// candidate callbacks. Construction starts no listener, consumer or Telegram bot.
func R1WebhookRoutes(h *webhook.Handler) (http.Handler, error) {
	if !h.R1PaymentsBound() {
		return nil, errors.New("r1_webhook_handler_required")
	}
	routes := http.NewServeMux()
	registerWebhookRoutes(routes, h, nil)
	return routes, nil
}
