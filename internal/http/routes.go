package http

import (
	"context"
	tele "gopkg.in/telebot.v3"
	"net/http"
	"remnawave-fusion/internal/container"
	"remnawave-fusion/internal/http/webhook"
	"time"
)

// The real router and the contract recorder implement the same registration
// interface; route coverage tests execute registration instead of parsing code.
type routeRegistrar interface {
	HandleFunc(string, func(http.ResponseWriter, *http.Request))
}

func registerHealthRoutes(routes routeRegistrar, app *container.Container) {
	RegisterPrivateMetrics(routes, app)
	routes.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	routes.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if app.DB == nil || app.DB.PingContext(ctx) != nil || app.State == nil || app.State.Client() == nil || app.State.Client().Ping(ctx).Err() != nil {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ready"))
	})
}

func registerWebhookRoutes(routes routeRegistrar, h *webhook.Handler, poller *tele.Webhook) {
	routes.HandleFunc("POST /payment/webhook", func(w http.ResponseWriter, r *http.Request) { h.HandleWebhook(w, r, "platega") })
	routes.HandleFunc("POST /payment/webhook/{provider}", func(w http.ResponseWriter, r *http.Request) { h.HandleWebhook(w, r, r.PathValue("provider")) })
	if poller != nil {
		routes.HandleFunc("POST /tg/webhook", poller.ServeHTTP)
	}
}
