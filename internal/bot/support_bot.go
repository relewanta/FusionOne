package bot

import (
	"context"
	"log/slog"
	"remnawave-fusion/internal/botui"
	"remnawave-fusion/internal/domain/actor"
	"strconv"
	"time"

	tele "gopkg.in/telebot.v3"

	"remnawave-fusion/internal/container"
	"remnawave-fusion/internal/service"
)

type SupportBotService struct {
	app     *container.Container
	teleBot *tele.Bot
}

func NewSupportBot(app *container.Container) *SupportBotService {
	if app.Config.SupportBotToken == "" {
		slog.Warn("SUPPORT_BOT_TOKEN is not set in .env, Support Bot will not be started")
		return nil
	}

	bot, err := tele.NewBot(tele.Settings{
		Token:  app.Config.SupportBotToken,
		Poller: &tele.LongPoller{Timeout: 10 * time.Second},
		Client: botui.Client(app.HTTPClient),
	})
	if err != nil {
		slog.Error("Support Bot initialization failed", "error", err)
		return nil
	}

	svc := &SupportBotService{
		app:     app,
		teleBot: bot,
	}
	svc.registerHandlers()
	return svc
}

func (s *SupportBotService) registerHandlers() {
	s.teleBot.Handle("/start", s.handleStart)
	s.teleBot.Handle(tele.OnText, s.handleUserMessage)
	s.teleBot.Handle(tele.OnMedia, s.handleUserMessage)
	s.teleBot.Handle(tele.OnPhoto, s.handleUserMessage)
	s.teleBot.Handle(tele.OnDocument, s.handleUserMessage)
	s.teleBot.Handle(tele.OnVideo, s.handleUserMessage)
	s.teleBot.Handle(tele.OnTopicClosed, s.handleTopicClosed)
}

func (s *SupportBotService) Start() {
	if s.teleBot == nil {
		return
	}
	go func() {
		slog.Info("Support Bot started (LONG POLLING)")
		s.teleBot.Start()
	}()
}

func (s *SupportBotService) Stop() {
	if s.teleBot != nil {
		s.teleBot.Stop()
		slog.Info("Support Bot shut down successfully")
	}
}

func (s *SupportBotService) GetTeleBot() *tele.Bot {
	return s.teleBot
}

func (s *SupportBotService) handleStart(c tele.Context) error {
	tgID := c.Sender().ID
	tgName := c.Sender().Username
	if tgName == "" {
		tgName = c.Sender().FirstName
	}

	ctx := context.Background()

	_, err := s.app.Repo.User.EnsureUserTelegram(ctx, tgID, tgName)
	if err != nil {
		return c.Send("❌ Ошибка при регистрации пользователя.")
	}

	s.app.State.MarkActive(s.app.Repo.DB(), tgID)

	welcomeMsg := "👋 <b>Здравствуйте! Вы перешли в отдел поддержки.</b>\n\n" +
		"Напишите ваш вопрос или проблему прямо в этот чат. Оператор ответит вам в ближайшее время."

	return c.Send(welcomeMsg, tele.ModeHTML)
}

func (s *SupportBotService) handleUserMessage(c tele.Context) error {
	msg := c.Message()
	ctx := context.Background()

	if msg == nil || msg.Chat == nil || c.Sender() == nil {
		return nil
	}
	if msg.Chat.ID == s.app.Config.SupportGroupID {
		admin, e := s.app.Repo.AdminUser.GetByTelegramID(ctx, c.Sender().ID)
		if e != nil || admin == nil || admin.ID <= 0 || (actor.Principal{Kind: actor.Staff, Channel: actor.Telegram, ID: strconv.Itoa(admin.ID), Role: admin.Role}).Authorize(actor.Support, "") != nil {
			return nil
		}
		ctx = actor.WithContext(ctx, actor.Principal{Kind: actor.Staff, Channel: actor.Telegram, ID: strconv.Itoa(admin.ID), Role: admin.Role})
		if msg.Text == "/close" {
			resText, err := s.app.Services.Support.HandleCloseCmdFromGroup(ctx, msg.ThreadID)
			if err != nil {
				return c.Send("Не удалось закрыть обращение. Повторите позже.")
			}
			return c.Send(resText)
		}
	}

	media := lazySupportMedia(s.teleBot, msg)

	if msg.Chat.ID == s.app.Config.SupportGroupID {
		name := c.Sender().FirstName
		if c.Sender().Username != "" {
			name = "@" + c.Sender().Username
		}
		if err := s.app.Services.Support.HandleAdminTopicMessage(ctx, msg.ThreadID, c.Sender().ID, name, msg.Text, msg.Caption, media); err != nil {
			return c.Send("Не удалось сохранить ответ. Повторите позже.")
		}
		return nil
	}
	tgID := c.Sender().ID
	tgName := c.Sender().Username
	if tgName == "" {
		tgName = c.Sender().FirstName
	}
	u, err := s.app.Repo.User.EnsureUserTelegram(ctx, tgID, tgName)
	if err != nil || u == nil {
		return nil
	}

	req := service.UserSupportMessageReq{
		SenderID:   u.ID,
		SenderName: tgName,
		Text:       msg.Text,
		Caption:    msg.Caption,
		Media:      media,
		RawMsg:     msg,
	}

	err = s.app.Services.Support.ProcessUserMessage(ctx, req)
	if err != nil {
		slog.Error("SupportBot: Error processing user message", "error", err)
	}

	return nil
}

func (s *SupportBotService) handleTopicClosed(c tele.Context) error {
	msg := c.Message()
	if msg == nil || msg.Chat == nil || c.Sender() == nil || msg.Chat.ID != s.app.Config.SupportGroupID {
		return nil
	}
	ctx := context.Background()
	admin, err := s.app.Repo.AdminUser.GetByTelegramID(ctx, c.Sender().ID)
	if err != nil || admin == nil || admin.ID <= 0 {
		return nil
	}
	p := actor.Principal{Kind: actor.Staff, Channel: actor.Telegram, ID: strconv.Itoa(admin.ID), Role: admin.Role}
	if p.Authorize(actor.Support, "") != nil {
		return nil
	}
	_, err = s.app.Services.Support.HandleCloseCmdFromGroup(actor.WithContext(ctx, p), msg.ThreadID)
	return err
}
