package http

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	tele "gopkg.in/telebot.v3"

	"remnawave-fusion/internal/container"
	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/http/webhook"
	"remnawave-fusion/internal/httputil"
	appMiddleware "remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/notifier"
)

type Server struct {
	app        *container.Container
	httpServer *http.Server
}

func NewServer(app *container.Container, teleBot *tele.Bot, webhookPoller *tele.Webhook) *Server {
	if strings.TrimSpace(app.Config.BotToken) == "" {
		webhookPoller = nil
	}
	mux := http.NewServeMux()

	notif := notifier.NewCompositeNotifier(teleBot, app.Repo, notifier.NewSMTPNotifier(app.Config), app.Config)
	adminH := admin.NewHandler(app.Config, app.Repo, app.Services, app.AsynqClient, app.State, notif)
	adminH.SetManagedLogs(app.ManagedLogs)
	webH := web.NewHandler(app.Config, app.Repo, app.Services, app.PayManager, app.RemClient, app.State, teleBot, app.Storage, app.AsynqClient)
	webhookH := webhook.NewHandler(app.Config, app.Repo, app.Services, app.PayManager, app.AsynqClient, teleBot)

	registerHealthRoutes(mux, app)
	registerWebRoutes(mux, webH, app.Config)
	registerAdminRoutes(mux, adminH, app.Config, app.Repo.AdminUser)
	registerWebhookRoutes(mux, webhookH, webhookPoller)
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.Dir("./static"))))

	handler := appMiddleware.CORS(app.Config)(appMiddleware.HostGuard(app.Config)(appMiddleware.SupportRequestSafety(app.Config)(appMiddleware.AdminRequestSafety(app.Config)(mux))))
	handler = appMiddleware.SessionSafety(app.Config, app.Repo)(handler)
	handler = appMiddleware.RequestID(handler)
	handler = appMiddleware.SecurityHeaders(handler)
	handler = appMiddleware.GlobalRateLimit(app.State)(handler)
	handler = appMiddleware.RequestTimeouts(15 * time.Second)(handler)
	handler = httputil.TrustedProxyHeaders(app.Config.TrustedProxyCIDRs)(handler)

	srv := &http.Server{
		Addr:              ":" + app.Config.Port,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		// Support attachments may be streamed for several minutes. Body size
		// limits and the reverse proxy's idle timeout bound slow uploads.
		ReadTimeout:    5 * time.Minute,
		WriteTimeout:   5 * time.Minute,
		IdleTimeout:    60 * time.Second,
		MaxHeaderBytes: 1 << 20,
	}

	return &Server{app: app, httpServer: srv}
}

func (s *Server) Start() {
	listener, err := net.Listen("tcp", s.httpServer.Addr)
	if err != nil {
		slog.Error("HTTP listener could not start", "error", err)
		os.Exit(1)
	}
	go func() {
		if err := s.httpServer.Serve(listener); err != nil && err != http.ErrServerClosed {
			slog.Error("HTTP server stopped unexpectedly", "error", err)
			os.Exit(1)
		}
	}()
}

func (s *Server) Stop(ctx context.Context) error {
	if s.httpServer != nil {
		return s.httpServer.Shutdown(ctx)
	}
	return nil
}
