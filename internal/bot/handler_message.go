package bot

import (
	"strings"

	tele "gopkg.in/telebot.v3"
)

func (h *Handler) handleMessage(c tele.Context) error {
	msg := c.Message()
	if msg == nil {
		return nil
	}

	tgID := c.Sender().ID
	if strings.HasPrefix(msg.Text, "/") {
		return nil
	}

	h.markActive(tgID)
	state, data := h.state.Get(tgID)

	if state != "" {
		if state == "admin_reply_ticket" {
			return h.processAdminTicketReply(c, data, msg)
		}
	}
	return nil
}

func (h *Handler) handleTopicClosed(c tele.Context) error { return nil }
