package bot

import (
	"fmt"
	tele "gopkg.in/telebot.v3"
	"html"
	"remnawave-fusion/internal/repository"
	"strings"
)

// Bound escaped bytes conservatively: UTF-16 units and visible characters are
// no greater than this budget, even for emoji, HTML entities and markup input.
const supportHistoryBudget = 3500
const historyTruncated = "\n… [история сокращена]"

type supportHistory struct{ HTML, Plain string }

func renderSupportHistory(ticket *repository.Ticket, messages []repository.TicketMessage) supportHistory {
	var raw strings.Builder
	fmt.Fprintf(&raw, "🎫 Тикет #%s\n👤 Пользователь: ID %s\nСтатус: %s\n\nПоследние сообщения:\n", shortTicketID(ticket.ID), ticket.UserID.String(), ticket.Status)
	start := len(messages) - 5
	if start < 0 {
		start = 0
	}
	for _, m := range messages[start:] {
		sender := "Пользователь"
		if m.SenderType == "admin" {
			sender = "Админ (" + m.SenderName + ")"
		}
		text := m.Text
		if text == "" && m.MediaType != "" {
			text = "[" + m.MediaType + "]"
		}
		fmt.Fprintf(&raw, "🗣 %s: %s\n", sender, text)
	}
	plain := raw.String()
	escaped := html.EscapeString(plain)
	if len(escaped) > supportHistoryBudget {
		var bounded strings.Builder
		used := 0
		budget := supportHistoryBudget - len(html.EscapeString(historyTruncated))
		for _, r := range plain {
			n := len(html.EscapeString(string(r)))
			if used+n > budget {
				break
			}
			bounded.WriteRune(r)
			used += n
		}
		plain = bounded.String() + historyTruncated
		escaped = html.EscapeString(plain)
	}
	return supportHistory{HTML: "<b>История поддержки</b>\n" + escaped, Plain: "История поддержки\n" + plain}
}

func sendSupportHistory(c tele.Context, history supportHistory, menu *tele.ReplyMarkup) error {
	err := c.Send(history.HTML, &tele.SendOptions{ReplyMarkup: menu, ParseMode: tele.ModeHTML, DisableWebPagePreview: true})
	if err == nil {
		return nil
	}
	// A transport timeout may have delivered the first message. Retry only an
	// explicit formatting rejection, never an ambiguous network failure.
	lower := strings.ToLower(err.Error())
	if !strings.Contains(lower, "parse entities") && !strings.Contains(lower, "unsupported start tag") && !strings.Contains(lower, "can't find end") {
		return err
	}
	// SendOptions overrides a bot-wide HTML default with an empty parse mode.
	return c.Send(history.Plain, &tele.SendOptions{ReplyMarkup: menu, DisableWebPagePreview: true})
}
