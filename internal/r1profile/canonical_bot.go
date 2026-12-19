package r1profile

import (
	"context"
	"fmt"
	"strings"
	"time"

	tele "gopkg.in/telebot.v3"
	"remnawave-fusion/internal/domain/actor"
)

// RegisterCanonicalBot installs reads on an explicitly supplied trusted Telegram
// transport. It never starts polling, registers a webhook or contacts Telegram.
// The serving main keeps external bot transport disabled until authorized.
func (s *CanonicalIngress) RegisterCanonicalBot(b *tele.Bot) error {
	if s == nil || b == nil || s.reader == nil {
		return ErrStartup
	}
	if s.mailingSender != nil {
		s.mailingSender.SetBot(b)
	}
	if s.customerNotifier != nil {
		s.customerNotifier.SetBot(b)
	}
	slots := make(chan struct{}, 2)
	read := func(status bool) tele.HandlerFunc {
		return func(c tele.Context) error {
			if !canonicalPrivateParticipant(c.Message(), s.c.ClosedTest) {
				return nil
			}
			if s.orders == nil {
				if status {
					return c.Send("Статус подписки временно недоступен.")
				}
				return c.Send("Список заказов временно недоступен.")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				return c.Send("Сервис временно недоступен.")
			}
			policy, err := s.reader.ReadSessionPolicy(ctx)
			if err != nil || policy.Available(s.c.Now()) != nil {
				return c.Send("Сервис восстанавливается. Попробуйте позже.")
			}
			var text string
			err = s.reader.WithCurrentEpoch(ctx, policy.Epoch, s.c.Now(), func(bound context.Context) error {
				u, e := s.users.ByTelegramID(bound, c.Sender().ID)
				if e != nil {
					return e
				}
				denied, e := s.security.SecurityDenied(bound, "user", u.ID.String())
				if e != nil || denied {
					return actor.ErrForbidden
				}
				bound = actor.WithContext(bound, actor.Principal{Kind: actor.User, Channel: actor.Telegram, ID: u.ID.String()})
				if status {
					view, e := s.orders.Conditions(bound, u.ID.String())
					if e != nil {
						return e
					}
					ready := func(v bool) string {
						if v {
							return "готов"
						}
						return "не подтверждён"
					}
					text = fmt.Sprintf("Обычный доступ: %s. Обходной доступ: %s.", ready(view.DirectReady), ready(view.BypassReady))
					if view.Current != nil {
						text += fmt.Sprintf("\nТекущий интервал до %s, мест: %d.", view.Current.End.UTC().Format(time.RFC3339), view.Current.Devices)
					}
					return nil
				}
				id := strings.TrimSpace(c.Message().Payload)
				if id != "" {
					view, e := s.orders.Read(bound, u.ID.String(), id)
					if e != nil {
						return e
					}
					text = fmt.Sprintf("%s · %s · %d,%02d ₽", view.ID, canonicalBotOrderStatus(view.Status), view.AmountMinor/100, view.AmountMinor%100)
					return nil
				}
				views, e := s.orders.History(bound, u.ID.String(), 5, "")
				if e != nil {
					return e
				}
				text = "Последние заказы:"
				for _, view := range views {
					text += fmt.Sprintf("\n%s · %s · %d,%02d ₽", view.ID, canonicalBotOrderStatus(view.Status), view.AmountMinor/100, view.AmountMinor%100)
				}
				if len(views) == 0 {
					text = "Заказов пока нет."
				}
				return nil
			})
			if err != nil {
				return c.Send("Данные недоступны. Откройте личный кабинет.")
			}
			// No invoice URLs, raw HWIDs, provider references or client-supplied text.
			return c.Send(text, &tele.SendOptions{DisableWebPagePreview: true})
		}
	}
	b.Handle("/orders", read(false))
	b.Handle("/status", read(true))
	menu := func(c tele.Context) error {
		if !canonicalPrivateParticipant(c.Message(), s.c.ClosedTest) {
			return nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := s.policy(ctx); err != nil {
			return c.Send("Сервис восстанавливается. Попробуйте позже.")
		}
		text := "КАЛИТКА VPN — управление подпиской, подключением и поддержкой."
		if s.c.ClosedTest != nil {
			text = "КАЛИТКА VPN · закрытый TEST. Аккаунт создаётся только через проверенный вход в Mini App."
		}
		miniAppURL := ""
		if s.c.Config != nil {
			miniAppURL = s.c.Config.MiniAppURL
		}
		if miniAppURL == "" {
			return c.Send(text)
		}
		markup := canonicalTelegramMenu(miniAppURL)
		return c.Send(text, &tele.SendOptions{ReplyMarkup: markup, DisableWebPagePreview: true})
	}
	b.Handle("/start", menu)
	b.Handle("/menu", menu)
	b.Handle("/help", menu)
	if s.c.Config != nil && s.c.Config.MiniAppURL != "" {
		b.Handle("/buy", canonicalTelegramShortcut(s.c.Config.MiniAppURL, "billing", "Покупка подписки доступна в личном кабинете.", s.c.ClosedTest))
		b.Handle("/renew", canonicalTelegramShortcut(s.c.Config.MiniAppURL, "billing", "Продление доступно в личном кабинете.", s.c.ClosedTest))
		b.Handle("/access", canonicalTelegramShortcut(s.c.Config.MiniAppURL, "setup", "Откройте настройки подключения в личном кабинете.", s.c.ClosedTest))
		b.Handle("/instructions", canonicalTelegramShortcut(s.c.Config.MiniAppURL, "setup", "Инструкции и настройки подключения доступны в Mini App.", s.c.ClosedTest))
		b.Handle("/support", canonicalTelegramShortcut(s.c.Config.MiniAppURL, "support", "Напишите в поддержку через личный кабинет.", s.c.ClosedTest))
	}
	return nil
}

func canonicalTelegramMenu(base string) *tele.ReplyMarkup {
	markup := &tele.ReplyMarkup{}
	markup.InlineKeyboard = [][]tele.InlineButton{
		{{Text: "Открыть Mini App", WebApp: &tele.WebApp{URL: canonicalTelegramURL(base, "")}}},
		{{Text: "Моя подписка", WebApp: &tele.WebApp{URL: canonicalTelegramURL(base, "account")}}, {Text: "Заказы и оплата", WebApp: &tele.WebApp{URL: canonicalTelegramURL(base, "billing")}}},
		{{Text: "Подключение", WebApp: &tele.WebApp{URL: canonicalTelegramURL(base, "setup")}}},
		{{Text: "Поддержка", WebApp: &tele.WebApp{URL: canonicalTelegramURL(base, "support")}}},
	}
	return markup
}

func canonicalTelegramShortcut(base, page, message string, policy *ClosedTestPolicy) tele.HandlerFunc {
	return func(c tele.Context) error {
		if !canonicalPrivateParticipant(c.Message(), policy) {
			return nil
		}
		markup := &tele.ReplyMarkup{InlineKeyboard: [][]tele.InlineButton{{{Text: "Открыть Mini App", WebApp: &tele.WebApp{URL: canonicalTelegramURL(base, page)}}}}}
		return c.Send(message, &tele.SendOptions{ReplyMarkup: markup, DisableWebPagePreview: true})
	}
}

func canonicalTelegramURL(base, page string) string {
	return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(page, "/")
}

func canonicalBotOrderStatus(status string) string {
	switch status {
	case "draft":
		return "Расчёт"
	case "creating", "unknown", "resolution_required":
		return "Уточняем оплату; повторно не оплачивайте"
	case "pending":
		return "Ожидаем оплату"
	case "paid", "access_pending":
		return "Оплата учтена; доступ подготавливается"
	case "purchased_scheduled":
		return "Покупка запланирована"
	case "fulfilled":
		return "Покупка учтена; готовность доступа смотрите в /status"
	case "cancelled":
		return "Заказ отменён"
	case "expired":
		return "Расчёт устарел"
	case "failed":
		return "Заказ не выполнен"
	case "refunded":
		return "Возврат учтён"
	default:
		return "Требует проверки в личном кабинете"
	}
}
