package bot

import (
	"fmt"
	"github.com/google/uuid"
	"strconv"

	tele "gopkg.in/telebot.v3"

	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
)

func (h *Handler) handleAdminMenu(c tele.Context) error {
	_, _, ok := h.authorizedAdmin(c)
	if !ok {
		return nil
	}

	menu := &tele.ReplyMarkup{}
	st := repository.GetSettings(h.repo.Settings, h.cfg)
	if st.SupportChannel == "telegram" || st.SupportChannel == "both" {
		menu.Inline(menu.Row(menu.Data("🆘 Открытые тикеты", "admin_tickets_list", "1")))
	}

	if len(menu.InlineKeyboard) == 0 {
		return c.Send("🎛 <b>Панель администратора</b>\n\nНет доступных действий в Telegram.", tele.ModeHTML)
	}
	return c.Send("🎛 <b>Панель администратора</b>\n\nВыберите действие:", menu, tele.ModeHTML)
}

func (h *Handler) handleAdminTicketsList(c tele.Context) error {
	page, _ := strconv.Atoi(c.Data())
	if page < 1 {
		page = 1
	}
	return h.sendAdminTicketsList(c, page)
}

func (h *Handler) sendAdminTicketsList(c tele.Context, page int) error {
	ctx, _, ok := h.authorizedAdmin(c)
	if !ok {
		return nil
	}
	st := repository.GetSettings(h.repo.Settings, h.cfg)
	if st.SupportChannel == "web" {
		return c.Respond(&tele.CallbackResponse{Text: "Только Web", ShowAlert: true})
	}

	tickets, err := h.repo.Ticket.ListAllWithDetails(ctx, "open")
	if err != nil {
		return c.Send("Ошибка загрузки")
	}

	limit := 10
	start := (page - 1) * limit
	end := start + limit
	if start >= len(tickets) {
		start = 0
		end = limit
	}
	if end > len(tickets) {
		end = len(tickets)
	}

	menu := &tele.ReplyMarkup{}
	var rows []tele.Row

	for _, t := range tickets[start:end] {
		name := t.TgUsername
		if name == "" {
			name = fmt.Sprintf("ID:%s", t.UserID.String()[:8])
		}
		rows = append(rows, menu.Row(menu.Data(fmt.Sprintf("🎫 #%s - @%s", shortTicketID(t.ID), name), "admin_ticket_view", t.ID)))
	}

	var nav []tele.Btn
	if page > 1 {
		nav = append(nav, menu.Data("⬅️", "admin_tickets_list", strconv.Itoa(page-1)))
	}
	if end < len(tickets) {
		nav = append(nav, menu.Data("➡️", "admin_tickets_list", strconv.Itoa(page+1)))
	}
	if len(nav) > 0 {
		rows = append(rows, menu.Row(nav...))
	}

	menu.Inline(rows...)
	return c.EditOrSend(fmt.Sprintf("🆘 <b>Открытые тикеты</b> (Всего: %d)", len(tickets)), menu, tele.ModeHTML)
}

func (h *Handler) sendAdminTicketView(c tele.Context, ticketID string) error {
	ctx, _, ok := h.authorizedAdmin(c)
	if !ok {
		return nil
	}
	ticket, err := h.repo.Ticket.GetByID(ctx, ticketID)
	if err != nil || ticket == nil {
		return c.Send("Тикет не найден")
	}

	msgs, _ := h.repo.Ticket.GetTicketMessages(ctx, ticketID)
	menu := &tele.ReplyMarkup{}
	if ticket.Status == "open" {
		menu.Inline(
			menu.Row(menu.Data("💬 Ответить", "admin_ticket_reply", ticket.ID)),
			menu.Row(menu.Data("🔒 Закрыть", "admin_ticket_close", ticket.ID)),
			menu.Row(menu.Data("🔙 Назад", "admin_tickets_list", "1")),
		)
	} else {
		menu.Inline(menu.Row(menu.Data("🔙 Назад", "admin_tickets_list", "1")))
	}
	return sendSupportHistory(c, renderSupportHistory(ticket, msgs), menu)
}

func (h *Handler) handleAdminTicketView(c tele.Context) error {
	if _, _, ok := h.authorizedAdmin(c); !ok {
		return nil
	}
	_ = c.Respond()
	_ = c.Delete()
	return h.sendAdminTicketView(c, c.Data())
}

func (h *Handler) handleAdminTicketReply(c tele.Context) error {
	if _, _, ok := h.authorizedAdmin(c); !ok {
		return nil
	}
	ticketID := c.Data()
	h.setState(c.Sender().ID, "admin_reply_ticket", ticketID)
	menu := &tele.ReplyMarkup{}
	menu.Inline(menu.Row(menu.Data("Отмена", "admin_ticket_view", ticketID)))
	return c.EditOrSend(fmt.Sprintf("Введите текст ответа для тикета #%s или отправьте файл:", shortTicketID(ticketID)), menu)
}

func (h *Handler) handleAdminTicketClose(c tele.Context) error {
	ctx, _, ok := h.authorizedAdmin(c)
	if !ok {
		return nil
	}
	if err := h.services.Support.CloseTicket(ctx, c.Data()); err != nil {
		return c.Send("Не удалось закрыть обращение.")
	}
	return h.sendAdminTicketsList(c, 1)
}

func (h *Handler) processAdminTicketReply(c tele.Context, ticketID string, msg *tele.Message) error {
	ctx, adminUser, ok := h.authorizedAdmin(c)
	if !ok {
		if c.Sender() != nil {
			h.clearState(c.Sender().ID)
		}
		return nil
	}

	media := lazySupportMedia(h.bot, msg)

	text := msg.Text
	if text == "" {
		text = msg.Caption
	}

	req := service.ReplyRequest{
		TicketID: ticketID, Text: text, AdminID: adminUser.ID, AdminName: adminUser.Name,
		Media: media, RequestID: uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("main-support:%d:%d", msg.Chat.ID, msg.ID))).String(),
	}
	if err := h.services.Support.ReplyToTicket(ctx, req); err != nil {
		return c.Send("Не удалось сохранить ответ. Повторите отправку.")
	}
	h.clearState(c.Sender().ID)
	_ = c.Send("✅ Ответ отправлен.")
	return h.sendAdminTicketView(c, ticketID)
}

func shortTicketID(id string) string {
	r := []rune(id)
	if len(r) > 6 {
		r = r[:6]
	}
	return string(r)
}
