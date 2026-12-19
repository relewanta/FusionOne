package bot

import tele "gopkg.in/telebot.v3"

func (h *Handler) Register() {
	if h.bot == nil {
		return
	}

	if h.r1Sessions != nil {
		h.bot.Use(h.restoreIngress)
	}

	// 1. Основные команды навигации
	h.bot.Handle("/start", h.handleProfile)
	h.bot.Handle("/menu", h.handleProfile)
	h.bot.Handle("/support", h.handleHelpMenu)
	h.bot.Handle("/traffic", h.handleBypassTraffic)

	h.bot.Handle("\flegal_accept", h.handleAcceptConsent)
	h.bot.Handle("\flegal_decline", h.handleDeclineConsent)
	// 2. Системные
	h.bot.Handle("\fcancel_state", h.handleCancelState)
	h.bot.Handle("\fconfirm_link_exec", h.handleConfirmLink)

	// 3. Поддержка
	h.bot.Handle("\fsupport_ticket", h.handleSupportTicket)
	h.bot.Handle("\fclose_t", h.handleCloseTicket)

	// 4. Текстовые сообщения и медиа
	h.bot.Handle(tele.OnText, h.handleMessage)
	h.bot.Handle(tele.OnMedia, h.handleMessage)
	h.bot.Handle(tele.OnPhoto, h.handleMessage)
	h.bot.Handle(tele.OnDocument, h.handleMessage)
	h.bot.Handle(tele.OnTopicClosed, h.handleTopicClosed)

	// 5. Админские команды (Оставляем для поддержки через ТГ)
	h.bot.Handle("/admin", h.staffOnly(h.handleAdminMenu))
	h.bot.Handle("\fadmin_tickets_list", h.staffOnly(h.handleAdminTicketsList))
	h.bot.Handle("\fadmin_ticket_view", h.staffOnly(h.handleAdminTicketView))
	h.bot.Handle("\fadmin_ticket_reply", h.staffOnly(h.handleAdminTicketReply))
	h.bot.Handle("\fadmin_ticket_close", h.staffOnly(h.handleAdminTicketClose))
}

func (h *Handler) handleCancelState(c tele.Context) error {
	h.clearState(c.Sender().ID)
	_ = c.Respond(&tele.CallbackResponse{Text: "Меню"})
	_ = c.Delete()
	return h.handleProfile(c)
}
