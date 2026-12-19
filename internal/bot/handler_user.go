package bot

import (
	"context"
	"fmt"
	"html"
	"log/slog"
	"remnawave-fusion/internal/repository"
	"strings"
	"time"

	tele "gopkg.in/telebot.v3"
)

func (h *Handler) handleProfile(c tele.Context) error {
	epoch, allowed := h.allowRestoreBot()
	if !allowed {
		return c.Send("Сервис восстанавливается. Попробуйте позже.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tgID := c.Sender().ID
	tgName := c.Sender().Username
	if tgName == "" {
		tgName = c.Sender().FirstName
	}
	h.markActive(tgID)

	if msg := c.Message(); msg != nil {
		if strings.HasPrefix(msg.Payload, "link_") {
			data := msg.Payload
			if h.r1Sessions != nil {
				data = epoch + "|" + data
			}
			h.setState(tgID, "confirm_tg_link", data)
			warningText := "⚠️ <b>Запрос на привязку аккаунта</b>\n\n" +
				"Вы перешли по ссылке для привязки этого Telegram к Web-аккаунту.\n\n" +
				"<i>Если вы не запрашивали привязку на сайте, проигнорируйте это сообщение.</i>\n\n" +
				"Подтвердить привязку?"

			return c.Send(warningText, ConfirmLinkMenu(), tele.ModeHTML)
		}
	}

	user, err := h.repo.User.EnsureUserTelegram(ctx, tgID, tgName)
	if err != nil {
		slog.Error("EnsureUserTelegram failed", "telegram_id", tgID, "error", err)
		return c.Send("❌ Ошибка загрузки профиля. Пожалуйста, попробуйте еще раз позже.")
	}

	ok, consentErr := h.requireConsent(c)
	if !ok {
		return consentErr
	}
	h.clearState(tgID)

	// Устанавливаем кнопку меню слева внизу
	if err := h.bot.SetMenuButton(c.Sender(), &tele.MenuButton{
		Type: tele.MenuButtonWebApp,
		Text: "Открыть",
		WebApp: &tele.WebApp{
			URL: h.cfg.MiniAppURL,
		},
	}); err != nil {
		slog.Warn("Could not set Telegram menu button", "error", err)
	}

	p, err := h.repo.NotificationPreferences(ctx, user.ID)
	if err != nil {
		return c.Send("Не удалось загрузить аккаунт. Попробуйте ещё раз через минуту.")
	}
	pending, e := h.repo.InitialTrialState(ctx, user.ID)
	if e != nil {
		return c.Send("Не удалось проверить активацию. Попробуйте позже.")
	}
	if pending.Status != "" && (!user.ExpireAt.Valid || !user.ExpireAt.Time.After(time.Now())) {
		text := "Условия приняты. Подключаем пробный доступ. Статус обновится в кабинете."
		if pending.Status == "configuration_error" {
			text = "Условия приняты. Пробный доступ пока недоступен. Напишите в поддержку — поможем подключиться."
		}
		if pending.Status == "retrying" {
			text = "Условия приняты. Пока не удалось активировать пробный доступ. Повторим автоматически. Если ожидание затянется, напишите в поддержку."
		}
		return c.Send(text, UserMainMenu(h.cfg.MiniAppURL, "home", "Открыть"))
	}
	text, action, label := startMessage(user, p, time.Now())
	return c.Send(text, UserMainMenu(h.cfg.MiniAppURL, action, label), tele.ModeHTML)
}

func startMessage(user *repository.User, p repository.NotificationPreferences, now time.Time) (string, string, string) {
	intro := "<b>Калитка VPN</b>\n\n"
	if !user.IsActive {
		return intro + "Доступ к аккаунту ограничен. Напишите в поддержку — поможем разобраться.", "support", "Связаться с поддержкой"
	}
	if !user.ExpireAt.Valid {
		return intro + "Выберите подписку, затем подключите телефон или компьютер по короткой инструкции. Подписка, устройства и помощь — в одном месте.", "billing", "Выбрать подписку"
	}
	if !user.ExpireAt.Time.After(now) {
		return intro + "Срок доступа закончился. Продлите подписку, чтобы снова пользоваться VPN.", "billing", "Продлить подписку"
	}
	loc, err := time.LoadLocation(p.Timezone)
	if err != nil {
		loc = time.UTC
	}
	text := intro + fmt.Sprintf("Доступ активен до <b>%s</b>.", html.EscapeString(user.ExpireAt.Time.In(loc).Format("02.01.2006, 15:04 (UTC-07:00)")))
	if !user.OnboardingCompleted {
		return text + "\n\nОткройте инструкцию: установите VPN-приложение и добавьте подписку.", "setup", "Подключить устройство"
	}
	return text + "\n\nВ кабинете можно продлить подписку, подключить другое устройство и обратиться за помощью.", "home", "Открыть"
}

func (h *Handler) handleHelpMenu(c tele.Context) error {
	_ = c.Respond()
	return c.EditOrSend("💡 <b>Служба поддержки</b>\n\nЕсли у вас возникли проблемы, вы можете написать нашему оператору.", HelpMenu(), tele.ModeHTML)
}

func (h *Handler) handleSupportTicket(c tele.Context) error {
	_ = c.Respond()
	botUser := h.getSupportBotUsername()
	if botUser == "" {
		return c.EditOrSend("🆘 <b>Служба поддержки</b>\n\nНапишите нашему администратору напрямую.", HelpMenu(), tele.ModeHTML)
	}
	link := "https://t.me/" + botUser
	menu := &tele.ReplyMarkup{}
	menu.Inline(
		menu.Row(menu.URL("💬 Перейти в чат поддержки", link)),
		menu.Row(menu.Data("🔙 Отмена", "cancel_state")),
	)
	return c.EditOrSend("🆘 <b>Служба поддержки</b>\n\nДля связи с оператором перейдите в нашего отдельного бота поддержки:", menu, tele.ModeHTML)
}

func (h *Handler) handleCloseTicket(c tele.Context) error {
	_ = c.Respond()
	return c.Edit("❌ Закрыто.")
}

func (h *Handler) handleConfirmLink(c tele.Context) error {
	epoch, allowed := h.allowRestoreBot()
	if !allowed {
		return c.Send("Сервис восстанавливается. Попробуйте позже.")
	}
	_ = c.Respond()
	tgID := c.Sender().ID
	tgName := c.Sender().Username
	if tgName == "" {
		tgName = c.Sender().FirstName
	}

	state, token := h.state.Get(tgID)
	if state != "confirm_tg_link" || token == "" {
		return c.EditOrSend("❌ Ссылка устарела или недействительна.", CancelStateMenu())
	}

	if h.r1Sessions != nil {
		saved, raw, found := strings.Cut(token, "|")
		if !found || saved != epoch {
			h.clearState(tgID)
			return c.EditOrSend("Ссылка устарела. Запросите новую ссылку в кабинете.")
		}
		token = raw
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	resMsg, err := h.services.AccountLink.ProcessTelegramLink(ctx, token, tgID, tgName)
	h.clearState(tgID)

	if err != nil {
		slog.Error("Account merge failed", "telegram_id", tgID, "error", err)
		_ = c.EditOrSend("❌ Ошибка привязки: " + err.Error())
	} else {
		_ = c.EditOrSend("✅ " + resMsg)
	}

	if h.r1Sessions != nil {
		return nil
	}
	return h.handleProfile(c)
}
