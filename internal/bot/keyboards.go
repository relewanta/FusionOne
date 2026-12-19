package bot

import (
	tele "gopkg.in/telebot.v3"
	"remnawave-fusion/internal/i18n"
	"remnawave-fusion/internal/service"
	"strings"
)

func UserMainMenu(appURL, action, label string) *tele.ReplyMarkup {
	menu := &tele.ReplyMarkup{}
	primaryURL := service.NotificationURL(appURL, action, "", true)
	buttons := []tele.Row{}
	if primaryURL != "" {
		buttons = append(buttons, menu.Row(menu.WebApp(label, &tele.WebApp{URL: primaryURL})))
	}
	if label != "Открыть" && primaryURL != "" {
		buttons = append(buttons, menu.Row(menu.WebApp("Открыть", &tele.WebApp{URL: appURL})))
	}
	if primaryURL != "" {
		buttons = append(buttons, menu.Row(menu.WebApp("Помощь", &tele.WebApp{URL: service.NotificationURL(appURL, "support", "", true)}), menu.WebApp("Уведомления", &tele.WebApp{URL: strings.TrimRight(appURL, "/") + "/account?notifications=1"})))
	}
	menu.Inline(buttons...)
	return menu
}

func ConfirmLinkMenu() *tele.ReplyMarkup {
	menu := &tele.ReplyMarkup{}
	menu.Inline(
		menu.Row(menu.Data("✅ Да, привязать аккаунт", "confirm_link_exec")),
		menu.Row(menu.Data("❌ Отмена", "cancel_state")),
	)
	return menu
}

func CancelStateMenu() *tele.ReplyMarkup {
	menu := &tele.ReplyMarkup{}
	menu.Inline(menu.Row(menu.Data(i18n.Get("bot.buttons.main_menu"), "cancel_state")))
	return menu
}

func HelpMenu() *tele.ReplyMarkup {
	menu := &tele.ReplyMarkup{}
	menu.Inline(
		menu.Row(menu.Data(i18n.Get("bot.buttons.write_support"), "support_ticket")),
	)
	return menu
}
