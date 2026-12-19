package bot

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"
	"html"
	"io"
	"net/http"
	"remnawave-fusion/internal/repository"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"
)

func TestSupportHistoryRendering(t *testing.T) {
	ticket := &repository.Ticket{ID: "x", UserID: uuid.MustParse("5db3bffc-50d2-4c1f-bd1c-8f638ea1da40"), Status: "open"}
	attack := `<a href="https://client.invalid/evil">Безопасная ссылка</a> & < >`
	messages := []repository.TicketMessage{{SenderType: "admin", SenderName: attack, Text: attack}, {Text: "", MediaType: "<document>"}}
	rendered := renderSupportHistory(ticket, messages)
	require.NotContains(t, rendered.HTML, "<a href=")
	require.NotContains(t, rendered.HTML, "<document>")
	require.Contains(t, rendered.HTML, html.EscapeString(attack))
	require.Contains(t, rendered.Plain, attack)
	require.Equal(t, strings.TrimPrefix(rendered.Plain, "История поддержки\n"), html.UnescapeString(strings.TrimPrefix(rendered.HTML, "<b>История поддержки</b>\n")))
	for _, text := range []string{strings.Repeat("😀<&", 6000), strings.Repeat("Я", 12000), strings.Repeat("&", 12000)} {
		t.Run(fmt.Sprint(len(text)), func(t *testing.T) {
			history := renderSupportHistory(ticket, []repository.TicketMessage{{SenderType: "admin", SenderName: "<&", Text: text}})
			require.Less(t, len(history.HTML), 4096)
			require.Less(t, len(utf16.Encode([]rune(history.Plain))), 4096)
			require.True(t, utf8.ValidString(history.HTML))
			require.True(t, utf8.ValidString(history.Plain))
			require.Contains(t, history.Plain, historyTruncated)
			require.Equal(t, strings.TrimPrefix(history.Plain, "История поддержки\n"), html.UnescapeString(strings.TrimPrefix(history.HTML, "<b>История поддержки</b>\n")))
		})
	}
	old := []repository.TicketMessage{{Text: "OLD-EXCLUDED"}, {Text: "one"}, {Text: "two"}, {Text: "three"}, {Text: "four"}, {Text: "five"}}
	require.NotContains(t, renderSupportHistory(ticket, old).Plain, "OLD-EXCLUDED")
	require.Contains(t, renderSupportHistory(ticket, old).Plain, "five")
}

type historyTransport struct {
	requests         []map[string]string
	failure          string
	transportFailure bool
}

func (s *historyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	fields := map[string]string{}
	if err = json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	s.requests = append(s.requests, fields)
	if s.transportFailure {
		return nil, errors.New("fixture timeout")
	}
	response := `{"ok":true,"result":{"message_id":1,"chat":{"id":77,"type":"private"}}}`
	if len(s.requests) == 1 && s.failure != "" {
		response = `{"ok":false,"error_code":400,"description":` + fmt.Sprintf("%q", s.failure) + `}`
	}
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(response)), Request: r}, nil
}
func TestSupportHistoryFallback(t *testing.T) {
	for _, mode := range []string{"format-error", "success", "network-error", "other-api-error"} {
		t.Run(mode, func(t *testing.T) {
			wire := &historyTransport{}
			switch mode {
			case "format-error":
				wire.failure = "Bad Request: can't parse entities"
			case "network-error":
				wire.transportFailure = true
			case "other-api-error":
				wire.failure = "Bad Request: chat not found"
			}
			b, err := tele.NewBot(tele.Settings{Token: "123:fixture", Offline: true, Synchronous: true, ParseMode: tele.ModeHTML, Client: &http.Client{Transport: wire}})
			require.NoError(t, err)
			c := b.NewContext(tele.Update{Message: &tele.Message{ID: 1, Chat: &tele.Chat{ID: 77, Type: tele.ChatPrivate}, Sender: &tele.User{ID: 77}}})
			history := renderSupportHistory(&repository.Ticket{ID: "ticket", Status: "open"}, []repository.TicketMessage{{SenderType: "admin", SenderName: "<&>", Text: `<a href="https://client.invalid">literal</a> &`}})
			menu := &tele.ReplyMarkup{}
			menu.Inline(menu.Row(menu.Data("Назад", "admin_tickets_list", "1")))
			err = sendSupportHistory(c, history, menu)
			if mode == "network-error" || mode == "other-api-error" {
				require.Error(t, err)
				require.Len(t, wire.requests, 1)
				return
			}
			require.NoError(t, err)
			require.Equal(t, "HTML", wire.requests[0]["parse_mode"])
			if mode == "format-error" {
				require.Len(t, wire.requests, 2)
				require.Empty(t, wire.requests[1]["parse_mode"], "must override bot default HTML")
				require.Equal(t, history.Plain, wire.requests[1]["text"])
				require.Equal(t, wire.requests[0]["reply_markup"], wire.requests[1]["reply_markup"])
			} else {
				require.Len(t, wire.requests, 1)
			}
		})
	}
}
