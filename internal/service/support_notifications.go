package service

import (
	"context"
	"fmt"
	tele "gopkg.in/telebot.v3"
	"html"
	"net/url"
	"strings"
	"time"
)

func safeSupportURL(raw, path string) string {
	u, err := url.Parse(strings.TrimRight(raw, "/") + path)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return ""
	}
	return u.String()
}

// The message and notification are committed together. Failed deliveries remain
// pending and are retried independently of HTTP requests and of the support bot.
func (s *SupportService) DeliverSupportNotifications(ctx context.Context) error {
	if s.notifier == nil {
		return fmt.Errorf("support notifier unavailable")
	}
	for i := 0; i < 5; i++ {
		n, err := s.repo.ClaimDelivery(ctx)
		if err != nil {
			return err
		}
		if n == nil {
			break
		}
		if strings.HasPrefix(n.Key, "automation:") {
			allowed, err := s.repo.MarketingAllowed(ctx, n.UserID)
			if err != nil {
				return err
			}
			if !allowed {
				if err = s.repo.CancelAutomationNotification(ctx, n); err != nil {
					return err
				}
				continue
			}
			p, err := s.repo.NotificationPreferences(ctx, n.UserID)
			if err != nil {
				return err
			}
			if next := p.NextAllowedTime(time.Now()); next.After(time.Now()) {
				if err = s.repo.DeferAutomationNotification(ctx, n, next); err != nil {
					return err
				}
				continue
			}
		}
		deliveryErr := s.notifier.Send(ctx, n.UserID, n.Body)
		if err := s.repo.FinishDelivery(ctx, n, deliveryErr == nil); err != nil {
			return err
		}
	}
	for i := 0; i < 10; i++ {
		n, err := s.repo.ClaimSupportNotification(ctx)
		if err != nil {
			return err
		}
		if n == nil {
			return nil
		}
		preferences, err := s.repo.NotificationPreferences(ctx, n.UserID)
		if err != nil {
			return err
		}
		if !preferences.Support {
			if err = s.repo.CancelSupportNotification(ctx, n, "Уведомления об ответах отключены пользователем"); err != nil {
				return err
			}
			continue
		}
		preview := []rune(n.Text)
		if len(preview) > 500 {
			preview = append(preview[:500], []rune("…")...)
		}
		text := "💬 <b>Поддержка ответила на ваше обращение</b>\n\n" + html.EscapeString(string(preview)) + "\n\nОткройте переписку, чтобы прочитать ответ и продолжить разговор."
		menu := &tele.ReplyMarkup{}
		app := safeSupportURL(s.cfg.MiniAppURL, "/support?chat=1")
		browser := safeSupportURL(s.cfg.UserDomain, "/dashboard?section=help&chat=1")
		if app != "" {
			menu.Inline(menu.Row(menu.WebApp("Прочитать ответ", &tele.WebApp{URL: app})))
		} else if browser != "" {
			menu.Inline(menu.Row(menu.URL("Прочитать ответ", browser)))
		}
		if browser != "" {
			text += "\n<a href=\"" + html.EscapeString(browser) + "\">Открыть личный кабинет</a>"
		}
		err = s.notifier.SendWithMarkup(ctx, n.UserID, text, menu)
		if finish := s.repo.FinishSupportNotification(ctx, n, err); finish != nil {
			return finish
		}
	}
	return nil
}
