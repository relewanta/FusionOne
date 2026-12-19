package bot

import (
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"
	"time"

	tele "gopkg.in/telebot.v3"
	"gopkg.in/telebot.v3/middleware"

	"remnawave-fusion/internal/botui"
	"remnawave-fusion/internal/container"
	appHttp "remnawave-fusion/internal/http"
)

type BotService struct {
	app           *container.Container
	teleBot       *tele.Bot
	supportBotSvc *SupportBotService
	webhookPoller *tele.Webhook
	httpServer    *appHttp.Server
}

func New(app *container.Container) *BotService {
	if strings.TrimSpace(app.Config.BotToken) == "" {
		// An absent token disables Telegram instead of exposing a webhook with a
		// predictable derived secret or creating an offline bot with identity 0.
		slog.Info("Main Telegram bot is not configured; starting web service only")
		support := NewSupportBot(app)
		if support != nil {
			app.SupportBot = support.GetTeleBot()
			app.Services.Support.SetSupportBot(app.SupportBot)
		}
		return &BotService{app: app, supportBotSvc: support, httpServer: appHttp.NewServer(app, nil, nil)}
	}
	var poller tele.Poller
	var webhookPoller *tele.Webhook

	if app.Config.WebhookDomain != "" {
		webhookPoller = &tele.Webhook{
			Endpoint:    &tele.WebhookEndpoint{PublicURL: app.Config.WebhookDomain + "/tg/webhook"},
			SecretToken: app.Config.WebhookSecret,
		}
		poller = webhookPoller
	} else {
		poller = &tele.LongPoller{Timeout: 10 * time.Second}
	}

	client := botui.Client(app.HTTPClient)
	teleBot, err := tele.NewBot(tele.Settings{
		Token:  app.Config.BotToken,
		Poller: poller,
		Client: client,
	})
	if err != nil {
		slog.Warn("Telegram unavailable at startup; starting web service with reconnecting bot poller", "error", err)
		teleBot, err = tele.NewBot(tele.Settings{Token: app.Config.BotToken, Poller: poller, Client: client, Offline: true})
		if err != nil {
			panic(err)
		}
		id, _ := strconv.ParseInt(strings.Split(app.Config.BotToken, ":")[0], 10, 64)
		teleBot.Me.ID = id
		if app.State.Client() != nil {
			if raw, e := app.State.Client().Get(context.Background(), "telegram:cached_identity").Bytes(); e == nil {
				var cached tele.User
				if json.Unmarshal(raw, &cached) == nil && cached.ID == id {
					teleBot.Me = &cached
				}
			}
		}

	}

	if teleBot.Me.Username != "" && app.State.Client() != nil {
		if raw, e := json.Marshal(teleBot.Me); e == nil {
			app.State.Client().Set(context.Background(), "telegram:cached_identity", raw, 7*24*time.Hour)
		}
	}
	app.TeleBot = teleBot

	supportBotSvc := NewSupportBot(app)
	if supportBotSvc != nil {
		app.SupportBot = supportBotSvc.GetTeleBot()
		app.Services.Support.SetSupportBot(app.SupportBot)
	}

	httpSrv := appHttp.NewServer(app, teleBot, webhookPoller)

	return &BotService{
		app:           app,
		teleBot:       teleBot,
		supportBotSvc: supportBotSvc,
		webhookPoller: webhookPoller,
		httpServer:    httpSrv,
	}
}

func (s *BotService) Start() {
	s.httpServer.Start()
	if s.teleBot == nil {
		if s.supportBotSvc != nil {
			s.supportBotSvc.Start()
		}
		return
	}
	if s.app.Config.WebhookDomain == "" {
		_ = s.teleBot.RemoveWebhook()
	}
	s.teleBot.Use(middleware.Recover())

	handler := NewHandler(s.app.Config, s.app.Repo, s.app.Services, s.app.PayManager, s.app.State, s.teleBot, s.app.SupportBot)
	handler.Register()

	if s.supportBotSvc != nil {
		s.supportBotSvc.Start()
	}

	if s.app.Config.WebhookDomain != "" {
		slog.Info("Main Bot started (WEBHOOKS)", "url", s.app.Config.WebhookDomain+"/tg/webhook")
	} else {
		slog.Info("Main Bot started (LONG POLLING)")
	}

	_ = s.teleBot.SetCommands([]tele.Command{
		{Text: "start", Description: "🏠 Главное меню"},
		{Text: "menu", Description: "Подписка и подключение"},
		{Text: "traffic", Description: "🌐 Пакеты трафика для обхода"},
		{Text: "support", Description: "🆘 Написать в поддержку"},
		{Text: "admin", Description: "🎛 Панель администратора"},
	})
	if s.app.Config.MiniAppURL != "" {
		// Telebot v3.3.8 dereferences chat even for the default menu. Telegram's
		// API selects the default menu when chat_id is omitted altogether.
		_, err := s.teleBot.Raw("setChatMenuButton", map[string]any{
			"menu_button": &tele.MenuButton{Type: tele.MenuButtonWebApp, Text: "Открыть", WebApp: &tele.WebApp{URL: s.app.Config.MiniAppURL}},
		})
		if err != nil {
			slog.Warn("Could not set default Telegram menu button", "error", err)
		}
	}

	s.teleBot.Start()
}

func (s *BotService) Stop() {
	if s.teleBot != nil {
		s.teleBot.Stop()
	}
	if s.supportBotSvc != nil {
		s.supportBotSvc.Stop()
	}
	if s.httpServer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.httpServer.Stop(ctx)
	}
	slog.Info("BotService shut down successfully")
}

func (s *BotService) GetTeleBot() *tele.Bot {
	return s.teleBot
}
