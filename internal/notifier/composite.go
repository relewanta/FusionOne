package notifier

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	tele "gopkg.in/telebot.v3"

	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
)

type CompositeNotifier struct {
	bot                *tele.Bot
	repo               *repository.Repository
	smtp               *SMTPNotifier
	settingsAppURL     string
	settingsBrowserURL string
}

func NewCompositeNotifier(bot *tele.Bot, repo *repository.Repository, smtp *SMTPNotifier, configs ...*config.Config) *CompositeNotifier {
	n := &CompositeNotifier{
		bot:  bot,
		repo: repo,
		smtp: smtp,
	}
	if len(configs) > 0 && configs[0] != nil {
		n.settingsAppURL = notificationSettingsURL(configs[0].MiniAppURL, true)
		n.settingsBrowserURL = notificationSettingsURL(configs[0].UserDomain, false)
	}
	return n
}
func notificationSettingsURL(base string, mini bool) string {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return ""
	}
	q := u.Query()
	q.Set("notifications", "1")
	if mini {
		u.Path = strings.TrimRight(u.Path, "/") + "/account"
	} else {
		u.Path = "/dashboard"
		q.Set("section", "profile")
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// SetBot позволяет прокинуть инстанс бота после его инициализации
func (n *CompositeNotifier) SetBot(bot *tele.Bot) {
	n.bot = bot
}

func (n *CompositeNotifier) SendToAdmin(tgID int64, text string, markup *tele.ReplyMarkup) error {
	if n.bot == nil || tgID == 0 {
		return fmt.Errorf("bot not initialized or tgID empty")
	}
	_, err := n.bot.Send(&tele.User{ID: tgID}, text, markup, tele.ModeHTML)
	return err
}

func (n *CompositeNotifier) Send(ctx context.Context, userID uuid.UUID, text string) error {
	u, err := n.repo.User.GetByID(ctx, userID)
	if err != nil {
		return err
	}

	if u.TelegramID.Valid && n.bot != nil {
		_, err := n.bot.Send(&tele.User{ID: u.TelegramID.Int64}, text, tele.ModeHTML)
		if err == nil {
			return nil
		}
		if !u.Email.Valid || n.smtp == nil {
			return err
		}
	}
	if u.Email.Valid && n.smtp != nil {
		htmlBody := fmt.Sprintf("<html><body style='font-family:sans-serif;'>%s</body></html>", strings.ReplaceAll(text, "\n", "<br>"))
		return n.smtp.SendEmail(u.Email.String, "Уведомление от VPN", htmlBody)
	}

	return fmt.Errorf("no notification method available")
}

func (n *CompositeNotifier) SendWithMarkup(ctx context.Context, userID uuid.UUID, text string, markup *tele.ReplyMarkup) error {
	u, err := n.repo.User.GetByID(ctx, userID)
	if err != nil {
		return err
	}

	if u.TelegramID.Valid && n.bot != nil {
		_, err := n.bot.Send(&tele.User{ID: u.TelegramID.Int64}, text, markup, tele.ModeHTML)
		if err == nil {
			return nil
		}
		if u.Email.Valid && n.smtp != nil {
			return n.smtp.SendEmail(u.Email.String, "Уведомление Калитка VPN", strings.ReplaceAll(text, "\n", "<br>"))
		}
		return err
	}
	return n.Send(ctx, userID, text)
}

func (n *CompositeNotifier) SendMailing(ctx context.Context, userID uuid.UUID, text string, mediaType string, mediaFileID string, rawMarkup string) error {
	u, err := n.repo.User.GetByID(ctx, userID)
	if err != nil {
		return err
	}
	var telegramID int64
	if u.TelegramID.Valid {
		telegramID = u.TelegramID.Int64
	}
	return n.SendMailingRecipient(ctx, userID, telegramID, u.Email.String, text, mediaType, mediaFileID, rawMarkup)
}

// SendMailingRecipient is used by the canonical worker, which already loaded
// the verified recipient channels from R1 tables and never reads legacy user
// columns.
func (n *CompositeNotifier) SendMailingRecipient(ctx context.Context, userID uuid.UUID, telegramID int64, email string, text string, mediaType string, mediaFileID string, rawMarkup string) error {
	allowed, err := n.repo.MarketingAllowed(ctx, userID)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrMarketingNotAllowed
	}
	p, err := n.repo.NotificationPreferences(ctx, userID)
	if err != nil {
		return err
	}
	if next := p.NextAllowedTime(time.Now()); next.After(time.Now()) {
		return &DeferredNotificationError{Until: next}
	}
	if telegramID > 0 && n.bot != nil {
		userTg := &tele.User{ID: telegramID}
		markup := buildMarkup(rawMarkup)
		if n.settingsAppURL != "" {
			if markup == nil {
				markup = &tele.ReplyMarkup{}
			}
			button := markup.WebApp("Уведомления", &tele.WebApp{URL: n.settingsAppURL})
			markup.InlineKeyboard = append(markup.InlineKeyboard, []tele.InlineButton{*button.Inline()})
		}

		switch mediaType {
		case "photo":
			_, err = n.bot.Send(userTg, &tele.Photo{File: tele.File{FileID: mediaFileID}, Caption: text}, markup, tele.ModeHTML)
		case "video":
			_, err = n.bot.Send(userTg, &tele.Video{File: tele.File{FileID: mediaFileID}, Caption: text}, markup, tele.ModeHTML)
		default:
			_, err = n.bot.Send(userTg, text, markup, tele.ModeHTML)
		}
		if err == nil || email == "" || n.smtp == nil {
			return err
		}
	}
	if email != "" && n.smtp != nil {
		if n.settingsBrowserURL != "" {
			text += "\n\n<a href=\"" + html.EscapeString(n.settingsBrowserURL) + "\">Настроить уведомления и отключить предложения</a>"
		}
		htmlBody := fmt.Sprintf("<html><body style='font-family:sans-serif;'>%s</body></html>", strings.ReplaceAll(text, "\n", "<br>"))
		return n.smtp.SendEmail(email, "Рассылка", htmlBody)
	}

	return fmt.Errorf("no notification method available")
}

func buildMarkup(raw string) *tele.ReplyMarkup {
	if raw == "" {
		return nil
	}
	menu := &tele.ReplyMarkup{}
	var rows []tele.Row
	lines := strings.Split(raw, "\n")
	for _, line := range lines {
		parts := strings.Split(line, "|")
		if len(parts) == 2 {
			rows = append(rows, menu.Row(menu.URL(strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]))))
		}
	}
	menu.Inline(rows...)
	return menu
}

func (n *CompositeNotifier) SendOTP(ctx context.Context, email, code string) error {
	if n.smtp == nil {
		return fmt.Errorf("SMTP is not configured")
	}
	return n.smtp.SendOTP(ctx, email, code)
}
